// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
	zlog "github.com/rs/zerolog/log"
)

// Cluster membership, in cluster mode on Postgres. Every instance beats in
// cluster_instances. The one holding the members lock publishes numbered
// lists of the live instances to cluster_member_lists, each in force from a
// time ahead. The cluster proxy reads them through GET /internal/v1/members.
// An instance out of the list in force, or whose beats fail, fences itself.
// Every time is the database's: only durations are measured here.

// membersLockKey is the advisory lock the publisher holds, "agentrqm" in
// ASCII. Like the migration lock's, it must never change.
const membersLockKey int64 = 0x6167656e7472716d

// The membership statements. Constant text; every value is a parameter.
const (
	sqlMembersInstancesTable = `CREATE UNLOGGED TABLE IF NOT EXISTS cluster_instances (
	instance_id text PRIMARY KEY,
	upstream_addr text NOT NULL,
	internal_addr text NOT NULL,
	started_at timestamptz NOT NULL,
	last_seen timestamptz NOT NULL,
	draining boolean NOT NULL DEFAULT false
)`
	// Logged, unlike the beats: a crash must never number a list again.
	sqlMembersListsTable = `CREATE TABLE IF NOT EXISTS cluster_member_lists (
	epoch bigint PRIMARY KEY,
	members jsonb NOT NULL,
	effective_at timestamptz NOT NULL,
	published_at timestamptz NOT NULL
)`
	// The lock's session needs idle_session_timeout, from Postgres 14.
	sqlMembersServerVersion = `SELECT current_setting('server_version_num')::int`
	// The migration lock, migrationLockKey, for the transaction.
	sqlMembersSchemaLock = `SELECT pg_advisory_xact_lock(27416758083416689)`
	// $5 is true on this process's first beat, which restarts started_at.
	// The row is taken only when it is this instance's own (the same
	// addresses) or stale ($6, the live window): a beat under the id of
	// another live instance changes no row, in one atomic statement.
	sqlMembersBeat = `INSERT INTO cluster_instances (instance_id, upstream_addr, internal_addr, started_at, last_seen, draining)
VALUES ($1, $2, $3, now(), now(), $4)
ON CONFLICT (instance_id) DO UPDATE SET
	upstream_addr = EXCLUDED.upstream_addr,
	internal_addr = EXCLUDED.internal_addr,
	started_at = CASE WHEN $5::boolean THEN EXCLUDED.started_at ELSE cluster_instances.started_at END,
	last_seen = EXCLUDED.last_seen,
	draining = EXCLUDED.draining
WHERE (cluster_instances.upstream_addr = EXCLUDED.upstream_addr AND cluster_instances.internal_addr = EXCLUDED.internal_addr)
	OR cluster_instances.last_seen < now() - make_interval(secs => $6)`
	sqlMembersView = `WITH clock AS (SELECT now() AS t),
cur AS (SELECT l.epoch, l.members, l.effective_at FROM cluster_member_lists l, clock WHERE l.effective_at <= clock.t ORDER BY l.epoch DESC LIMIT 1),
nxt AS (SELECT l.epoch, l.members, l.effective_at FROM cluster_member_lists l, clock WHERE l.effective_at > clock.t ORDER BY l.epoch LIMIT 1)
SELECT clock.t, cur.epoch, cur.members, cur.effective_at, nxt.epoch, nxt.members, nxt.effective_at
FROM clock LEFT JOIN cur ON true LEFT JOIN nxt ON true`
	// The lock, and only with it the timeouts that end its session, and so
	// the lock, once the holder goes quiet: idle, idle in a transaction, or
	// not acknowledging what the server sends. A session that does not get
	// the lock is left as it was, and goes back to the pool.
	sqlMembersTryLock = `SELECT CASE WHEN pg_try_advisory_lock($1) THEN
	set_config('idle_session_timeout', $2, false) IS NOT NULL AND
	set_config('idle_in_transaction_session_timeout', $2, false) IS NOT NULL AND
	set_config('tcp_user_timeout', $2, false) IS NOT NULL
ELSE false END`
	sqlMembersNewest = `SELECT members, effective_at > now() FROM cluster_member_lists ORDER BY epoch DESC LIMIT 1`
	sqlMembersLive   = `SELECT instance_id, upstream_addr, internal_addr FROM cluster_instances
WHERE NOT draining AND last_seen >= now() - make_interval(secs => $1) ORDER BY instance_id`
	sqlMembersPublish = `INSERT INTO cluster_member_lists (epoch, members, effective_at, published_at)
SELECT COALESCE(max(epoch), 0) + 1, $1::jsonb, now() + make_interval(secs => $2), now() FROM cluster_member_lists
RETURNING epoch, effective_at`
	sqlMembersDeleteStale = `DELETE FROM cluster_instances WHERE last_seen < now() - make_interval(secs => $1)`
	sqlMembersDeleteOld   = `DELETE FROM cluster_member_lists
WHERE epoch < (SELECT max(epoch) FROM cluster_member_lists WHERE effective_at <= now())`
)

// The reasons a fence is counted by.
const (
	fenceNotListed = "not_listed"
	fenceHeartbeat = "heartbeat"
)

// membersTimings are membership's periods; tests shorten them.
type membersTimings struct {
	// Tick is how often an instance beats, reads the lists, and tries the
	// lock or publishes.
	Tick time.Duration
	// Live is how recent a beat must be, by the database's clock, for its
	// instance to be listed.
	Live time.Duration
	// Lead is how far after its publication a list takes effect.
	Lead time.Duration
	// FenceAfter is how long beats may fail before the instance fences.
	FenceAfter time.Duration
	// Cleanup is how often the publisher deletes stale beats and lists.
	Cleanup time.Duration
	// Stale is how old a beat is when the cleanup deletes it.
	Stale time.Duration
}

var defaultMembersTimings = membersTimings{
	Tick:       time.Second,
	Live:       3 * time.Second,
	Lead:       5 * time.Second,
	FenceAfter: 3 * time.Second,
	Cleanup:    time.Minute,
	Stale:      time.Minute,
}

// memberDB is the pool membership uses: *sql.DB.
type memberDB interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	BeginTx(ctx context.Context, opts *sql.TxOptions) (*sql.Tx, error)
	Conn(ctx context.Context) (*sql.Conn, error)
}

// joinClusterMembers puts the node in the live list kept in db. checkCluster
// demands Postgres, so only a database handed to New, in tests, can be
// another, and that runs without a live list.
func joinClusterMembers(ctx context.Context, n *clusterNode, db dbconn.DBConn, cl ClusterConfig) error {
	conn := db.Conn(ctx)
	if conn.Dialector.Name() != "postgres" {
		zlog.Warn().Msg("[cluster] the database is not Postgres: this instance keeps no live list and never fences")
		return nil
	}
	sqlDB, err := conn.DB()
	if err != nil {
		return fmt.Errorf("cluster: the membership pool: %w", err)
	}
	return n.joinMembers(ctx, sqlDB, cl.UpstreamAddr, cl.InternalAddr, defaultMembersTimings)
}

// membership is this instance's part in the cluster's live list.
type membership struct {
	db      memberDB
	self    entity.ClusterMember
	t       membersTimings
	metrics *clusterMetrics
	// onFence drops what this instance holds for its accounts and stops it
	// recording more; onUnfence lets it record them again.
	onFence   func()
	onUnfence func()

	draining atomic.Bool
	// started is set by the first beat that lands, which set started_at.
	started atomic.Bool
	// fenced is read on every internal call; written under mu.
	fenced atomic.Bool

	mu sync.Mutex
	// armed is the epoch of the waiting list whose switch timer will fence
	// this instance, as it leaves it out, or unfence it, as it names it
	// while the list in force does not; 0 for none.
	armed    int64
	switchAt *time.Timer
	watchdog *time.Timer

	// lock is the session holding the members lock, nil when another
	// instance holds it. Only the lead loop uses it.
	lock        *sql.Conn
	lastCleanup time.Time
	// holding mirrors lock != nil, for readers outside the lead loop.
	holding atomic.Bool

	cancel context.CancelFunc
	done   sync.WaitGroup
}

// newMembership creates the tables if they are missing and returns the
// membership, fenced: the instance serves once a list in force names it.
func newMembership(ctx context.Context, db memberDB, self entity.ClusterMember, t membersTimings, m *clusterMetrics, onFence, onUnfence func()) (*membership, error) {
	var version int
	if err := db.QueryRowContext(ctx, sqlMembersServerVersion).Scan(&version); err != nil {
		return nil, fmt.Errorf("cluster: read the Postgres version: %w", err)
	}
	if err := membersServerSupported(version); err != nil {
		return nil, err
	}
	if err := createMembersTables(ctx, db); err != nil {
		return nil, fmt.Errorf("cluster: create the membership tables: %w", err)
	}
	ms := &membership{db: db, self: self, t: t, metrics: m, onFence: onFence, onUnfence: onUnfence}
	// The first beat, here, so a start under a live instance's id stops.
	if err := ms.write(ctx); err != nil {
		if errors.Is(err, errInstanceIDTaken) {
			return nil, fmt.Errorf("cluster: another live instance uses the instance id %q: give every instance its own idgen.node (MONOFLAKE_NODE), and its own cluster.instanceId (AGENTRQ_INSTANCE_ID) if one is set", self.ID)
		}
		return nil, fmt.Errorf("cluster: the first heartbeat: %w", err)
	}
	ms.started.Store(true)
	// Fenced already, so it fires to no effect until a beat lands.
	ms.watchdog = time.AfterFunc(t.FenceAfter, func() { ms.fence(fenceHeartbeat) })
	ms.fenced.Store(true)
	onFence()
	m.fencedNow(true)
	return ms, nil
}

// membersServerSupported refuses a Postgres before 14, which has no
// idle_session_timeout: no instance could ever hold the members lock, and
// every one would stay fenced.
func membersServerSupported(version int) error {
	if version < 140000 {
		return fmt.Errorf("cluster: cluster mode needs Postgres 14 or later; this server is %d", version)
	}
	return nil
}

// createMembersTables runs under the migration lock, taken for the
// transaction, as two instances creating one table at once can fail.
func createMembersTables(ctx context.Context, db memberDB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, q := range []string{sqlMembersSchemaLock, sqlMembersInstancesTable, sqlMembersListsTable} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// start beats, reads the lists and leads until stop.
func (ms *membership) start() {
	ctx, cancel := context.WithCancel(context.Background())
	ms.cancel = cancel
	for _, loop := range []func(context.Context){ms.tick, ms.lead} {
		ms.done.Add(1)
		go func() {
			defer ms.done.Done()
			ticker := time.NewTicker(ms.t.Tick)
			defer ticker.Stop()
			for {
				loop(ctx)
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
			}
		}()
	}
}

// stop ends the loops and lets go of the lock at once, so another instance
// takes it over at its next try.
func (ms *membership) stop() {
	ms.cancel()
	ms.done.Wait()
	ms.dropLock(nil)
	ms.mu.Lock()
	defer ms.mu.Unlock()
	ms.watchdog.Stop()
	ms.disarmLocked()
}

// drain marks this instance draining, at once, so the next list leaves it
// out, and waits until that list is in force and this instance fenced: until
// then the proxy still sends it its accounts. A list may be waiting already,
// so that is up to two leads and the ticks to read them; ctx ends it sooner.
func (ms *membership) drain(ctx context.Context) {
	ms.draining.Store(true)
	_ = ms.beat(ctx)
	ctx, cancel := context.WithTimeout(ctx, 2*ms.t.Lead+3*ms.t.Tick)
	defer cancel()
	poll := time.NewTicker(10 * time.Millisecond)
	defer poll.Stop()
	for !ms.fenced.Load() {
		select {
		case <-ctx.Done():
			zlog.Warn().Str("instance", ms.self.ID).Msg("[cluster] stopping before a list without this instance is in force")
			return
		case <-poll.C:
		}
	}
}

// tick beats and, when the beat lands, judges this instance by the lists.
// Fenced, it first fences again, which sweeps what a request in flight at
// the fence may have left.
func (ms *membership) tick(ctx context.Context) {
	if ms.fenced.Load() {
		ms.onFence()
	}
	if ms.beat(ctx) != nil {
		return
	}
	sent := time.Now()
	v, err := ms.members(ctx)
	if err != nil {
		zlog.Warn().Err(err).Msg("[cluster] read the live list")
		return
	}
	ms.judge(v, time.Since(sent))
}

// beat records this instance as live, at the database's now(). A beat that
// fails is counted; FenceAfter of them fences the instance.
func (ms *membership) beat(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, ms.t.Tick)
	defer cancel()
	err := ms.write(ctx)
	ms.metrics.heartbeat(err == nil)
	switch {
	case errors.Is(err, errInstanceIDTaken):
		// Its row went stale, and another instance took the id: beat no more
		// over it, and let the watchdog fence this one.
		zlog.Error().Str("instance", ms.self.ID).Msg("[cluster] another live instance took this instance id: fencing; give every instance its own idgen.node (MONOFLAKE_NODE)")
		return err
	case err != nil:
		zlog.Warn().Err(err).Msg("[cluster] a heartbeat failed")
		return err
	}
	ms.mu.Lock()
	ms.watchdog.Reset(ms.t.FenceAfter)
	ms.mu.Unlock()
	return nil
}

// errInstanceIDTaken is a beat that changed no row: another live instance
// beats under this id, at other addresses.
var errInstanceIDTaken = errors.New("cluster: another live instance uses this instance id")

// write upserts this instance's row, unless another live instance holds it.
func (ms *membership) write(ctx context.Context) error {
	res, err := ms.db.ExecContext(ctx, sqlMembersBeat, ms.self.ID, ms.self.UpstreamAddr, ms.self.InternalAddr, ms.draining.Load(), !ms.started.Load(), ms.t.Live.Seconds())
	if err != nil {
		return err
	}
	// The driver reads the count from the command tag: it never fails.
	if n, _ := res.RowsAffected(); n == 0 {
		return errInstanceIDTaken
	}
	return nil
}

// members reads the database's clock, the list in force and the one
// waiting, in one statement.
func (ms *membership) members(ctx context.Context) (entity.ClusterMembers, error) {
	ctx, cancel := context.WithTimeout(ctx, ms.t.Tick)
	defer cancel()
	var (
		v                          entity.ClusterMembers
		curEpoch, nxtEpoch         sql.NullInt64
		curMembers, nxtMembers     []byte
		curEffective, nxtEffective sql.NullTime
	)
	if err := ms.db.QueryRowContext(ctx, sqlMembersView).Scan(&v.Now, &curEpoch, &curMembers, &curEffective, &nxtEpoch, &nxtMembers, &nxtEffective); err != nil {
		return v, err
	}
	var err error
	if v.Current, err = memberList(curEpoch, curMembers, curEffective); err != nil {
		return v, err
	}
	v.Next, err = memberList(nxtEpoch, nxtMembers, nxtEffective)
	return v, err
}

// storedMember is a member as a list's jsonb holds it.
type storedMember struct {
	ID           string `json:"id"`
	UpstreamAddr string `json:"upstreamAddr"`
	InternalAddr string `json:"internalAddr"`
}

func memberList(epoch sql.NullInt64, members []byte, effective sql.NullTime) (*entity.ClusterMemberList, error) {
	if !epoch.Valid {
		return nil, nil
	}
	l := &entity.ClusterMemberList{Epoch: epoch.Int64, EffectiveAt: effective.Time}
	stored, err := readMembers(members)
	if err != nil {
		return nil, fmt.Errorf("list %d: %w", epoch.Int64, err)
	}
	for _, m := range stored {
		l.Members = append(l.Members, entity.ClusterMember(m))
	}
	return l, nil
}

func readMembers(b []byte) ([]storedMember, error) {
	var out []storedMember
	err := json.Unmarshal(b, &out)
	return out, err
}

// judge fences this instance when the list in force leaves it out, and
// unfences it when it names it. When the waiting list changes that, a timer
// does it at that list's time, measured from the database's now: one that
// fences fires at the switch or before it, less took, the read's own time;
// one that unfences fires at the switch or after it, never before. So an
// account's old owner always stops before its new one starts.
func (ms *membership) judge(v entity.ClusterMembers, took time.Duration) {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	listed := v.Current.Has(ms.self)
	if listed {
		ms.unfenceLocked()
	} else {
		ms.fenceLocked(fenceNotListed)
	}
	if v.Next == nil || v.Next.Has(ms.self) == listed {
		ms.disarmLocked()
		return
	}
	if ms.armed == v.Next.Epoch {
		return
	}
	ms.disarmLocked()
	epoch := v.Next.Epoch
	ms.armed = epoch
	wait := v.Next.EffectiveAt.Sub(v.Now)
	if listed {
		wait -= took
	}
	ms.switchAt = time.AfterFunc(max(wait, 0), func() {
		ms.mu.Lock()
		defer ms.mu.Unlock()
		if ms.armed != epoch {
			return
		}
		ms.armed = 0
		if listed {
			ms.fenceLocked(fenceNotListed)
		} else {
			ms.unfenceLocked()
		}
	})
}

func (ms *membership) disarmLocked() {
	if ms.switchAt != nil {
		ms.switchAt.Stop()
	}
	ms.armed, ms.switchAt = 0, nil
}

// fence is the heartbeat watchdog's: it also disarms a switch, so a timer
// armed to unfence never does while the beats fail. Only a read after a
// beat that lands unfences again.
func (ms *membership) fence(reason string) {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	ms.disarmLocked()
	ms.fenceLocked(reason)
}

func (ms *membership) fenceLocked(reason string) {
	if ms.fenced.Load() {
		return
	}
	ms.fenced.Store(true)
	ms.onFence()
	ms.metrics.fence(reason)
	zlog.Warn().Str("reason", reason).Str("instance", ms.self.ID).Msg("[cluster] fenced: this instance stops serving its accounts")
}

func (ms *membership) unfenceLocked() {
	if !ms.fenced.Load() {
		return
	}
	ms.fenced.Store(false)
	ms.onUnfence()
	ms.metrics.fencedNow(false)
	zlog.Info().Str("instance", ms.self.ID).Msg("[cluster] in the list in force: this instance serves its accounts")
}

// lead tries the members lock, and holding it publishes and cleans up. Any
// error lets go of the lock: the session is dropped, and the lock with it.
func (ms *membership) lead(ctx context.Context) {
	if ms.lock == nil && !ms.acquire(ctx) {
		return
	}
	if err := ms.publish(ctx); err != nil {
		ms.dropLock(err)
		return
	}
	if time.Since(ms.lastCleanup) < ms.t.Cleanup {
		return
	}
	if err := ms.cleanup(ctx); err != nil {
		ms.dropLock(err)
		return
	}
	ms.lastCleanup = time.Now()
}

// acquire tries the lock on a session of its own, which holds it while it
// lives. The server ends the session, and the lock, once it goes quiet for
// three ticks, idle or mid-transaction, so a holder cut off from the
// database cannot keep it. A session that did not get the lock goes back to
// the pool, so trying opens no connection; one whose try failed is closed,
// as it may hold the lock.
func (ms *membership) acquire(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, ms.t.Tick)
	defer cancel()
	conn, err := ms.db.Conn(ctx)
	if err != nil {
		return false
	}
	var got bool
	if err := conn.QueryRowContext(ctx, sqlMembersTryLock, membersLockKey, strconv.FormatInt((3*ms.t.Tick).Milliseconds(), 10)).Scan(&got); err != nil {
		discard(conn)
		return false
	}
	if !got {
		_ = conn.Close()
		return false
	}
	ms.lock = conn
	ms.holding.Store(true)
	ms.lastCleanup = time.Time{}
	ms.metrics.lockHeld(true)
	zlog.Info().Str("instance", ms.self.ID).Msg("[cluster] holding the members lock: this instance publishes the live list")
	return true
}

// dropLock closes the lock's session, which releases the lock.
func (ms *membership) dropLock(err error) {
	if ms.lock == nil {
		return
	}
	discard(ms.lock)
	ms.lock = nil
	ms.holding.Store(false)
	ms.metrics.lockHeld(false)
	if err != nil {
		zlog.Warn().Err(err).Msg("[cluster] let go of the members lock")
	}
}

// discard closes conn instead of handing it back to the pool, where it
// could still hold the lock.
func discard(conn *sql.Conn) {
	_ = conn.Raw(func(any) error { return driver.ErrBadConn })
	_ = conn.Close()
}

// publish adds a list when the live set differs from the newest list. It
// runs on the lock's session, so it writes only while that session, and so
// the lock, lives; a second writer would collide on the epoch, never
// overwrite. While a list waits for its time, no other is published: there
// is never more than one next.
func (ms *membership) publish(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, ms.t.Tick)
	defer cancel()
	tx, err := ms.lock.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var (
		newest  []byte
		waiting bool
	)
	switch err := tx.QueryRowContext(ctx, sqlMembersNewest).Scan(&newest, &waiting); {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return err
	case waiting:
		return tx.Commit()
	}
	live, err := liveMembers(ctx, tx, ms.t.Live)
	if err != nil {
		return err
	}
	if len(live) == 0 {
		return tx.Commit()
	}
	if newest != nil {
		published, err := readMembers(newest)
		if err != nil {
			return err
		}
		if slices.Equal(published, live) {
			return tx.Commit()
		}
	}
	body, _ := json.Marshal(live)
	var (
		epoch     int64
		effective time.Time
	)
	if err := tx.QueryRowContext(ctx, sqlMembersPublish, string(body), ms.t.Lead.Seconds()).Scan(&epoch, &effective); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	ms.metrics.published()
	zlog.Info().Int64("epoch", epoch).Time("effective_at", effective).Int("members", len(live)).Msg("[cluster] published a live list")
	return nil
}

// liveMembers are the instances that beat within live, by the database's
// clock, and are not draining, by id.
func liveMembers(ctx context.Context, tx *sql.Tx, live time.Duration) ([]storedMember, error) {
	rows, err := tx.QueryContext(ctx, sqlMembersLive, live.Seconds())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []storedMember
	for rows.Next() {
		var m storedMember
		if err := rows.Scan(&m.ID, &m.UpstreamAddr, &m.InternalAddr); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// cleanup deletes the beats older than Stale and the lists before the one
// in force.
func (ms *membership) cleanup(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, ms.t.Tick)
	defer cancel()
	if _, err := ms.lock.ExecContext(ctx, sqlMembersDeleteStale, ms.t.Stale.Seconds()); err != nil {
		return err
	}
	_, err := ms.lock.ExecContext(ctx, sqlMembersDeleteOld)
	return err
}
