// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clustermembers

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/ownedaccounts"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	membersrepo "github.com/agentrq/agentrq/backend/internal/repository/clustermembers"
	"github.com/agentrq/agentrq/backend/internal/service/bootclock"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// fastMembers are membership's periods shortened for tests; the ratios
// between them are the real ones'.
var fastMembers = Timings{
	Tick:       50 * time.Millisecond,
	Live:       400 * time.Millisecond,
	Lead:       600 * time.Millisecond,
	FenceAfter: 400 * time.Millisecond,
	Cleanup:    time.Hour,
	Stale:      time.Minute,
}

// handMembers are fastMembers for a member driven by hand: a busy machine
// takes longer between two steps than the loops' Tick and Live allow.
func handMembers() Timings {
	t := fastMembers
	t.Tick, t.Live = 10*time.Second, time.Minute
	return t
}

const errFlaky err = "flaky: refused"

// membersLockKey is the repository's members lock, which tests look for
// in pg_locks.
const membersLockKey int64 = 0x6167656e7472716d

// fakeMetrics counts what membership reports.
type fakeMetrics struct {
	mu                 sync.Mutex
	ok, failed         int
	held               bool
	publishes          int
	fences             map[string]int
	fenced, fencedSeen bool
	// fencedAt is when the last fence was counted, as the fence ran;
	// unfencedAt the same for the last unfence.
	fencedAt, unfencedAt time.Time
}

func newFakeMetrics() *fakeMetrics { return &fakeMetrics{fences: map[string]int{}} }

func (m *fakeMetrics) Heartbeat(ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if ok {
		m.ok++
	} else {
		m.failed++
	}
}

func (m *fakeMetrics) LockHeld(held bool) { m.mu.Lock(); m.held = held; m.mu.Unlock() }
func (m *fakeMetrics) Published()         { m.mu.Lock(); m.publishes++; m.mu.Unlock() }

func (m *fakeMetrics) Fence(reason string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.fences[reason]++
	m.fenced, m.fencedSeen = true, true
	m.fencedAt = time.Now()
}

// lastFence is when the last fence ran, zero for none.
func (m *fakeMetrics) lastFence() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.fencedAt
}

func (m *fakeMetrics) FencedNow(fenced bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.fenced, m.fencedSeen = fenced, true
	if !fenced {
		m.unfencedAt = time.Now()
	}
}

func (m *fakeMetrics) lastUnfence() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.unfencedAt
}

func (m *fakeMetrics) fenceCount(reason string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.fences[reason]
}

func (m *fakeMetrics) heartbeats() (ok, failed int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.ok, m.failed
}

func (m *fakeMetrics) published() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.publishes
}

func (m *fakeMetrics) fencedGauge() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.fenced
}

// funcFencer is a Fencer of two functions.
type funcFencer struct{ fence, unfence func() }

func (f funcFencer) Fence()   { f.fence() }
func (f funcFencer) Unfence() { f.unfence() }

var noFencer = funcFencer{fence: func() {}, unfence: func() {}}

// ownedFencer fences an owned set, as the app does.
func ownedFencer(owned ownedaccounts.Controller) Fencer {
	return funcFencer{fence: func() { owned.Fence() }, unfence: owned.Unfence}
}

// flakyDB is a membership pool whose calls fail on demand.
type flakyDB struct {
	*sql.DB
	failBeats, failQuery, failBegin, failConn atomic.Bool
	// oldServer makes the server version read say Postgres 13.
	oldServer atomic.Bool
}

func (f *flakyDB) QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row {
	// A beat reads its row back: failBeats fails it, failQuery every read.
	fail := &f.failQuery
	if strings.HasPrefix(q, "INSERT INTO cluster_instances") {
		fail = &f.failBeats
	}
	if fail.Load() {
		done, cancel := context.WithCancel(ctx)
		cancel()
		return f.DB.QueryRowContext(done, q, args...)
	}
	if strings.Contains(q, "server_version_num") && f.oldServer.Load() {
		return f.DB.QueryRowContext(ctx, `SELECT 130022`)
	}
	return f.DB.QueryRowContext(ctx, q, args...)
}

func (f *flakyDB) BeginTx(ctx context.Context, opts *sql.TxOptions) (*sql.Tx, error) {
	if f.failBegin.Load() {
		return nil, errFlaky
	}
	return f.DB.BeginTx(ctx, opts)
}

func (f *flakyDB) Conn(ctx context.Context) (*sql.Conn, error) {
	if f.failConn.Load() {
		return nil, errFlaky
	}
	return f.DB.Conn(ctx)
}

func openPG(t *testing.T, dsn string) *sql.DB {
	t.Helper()
	conn, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	db, err := conn.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// freshPostgres is an empty database on AGENTRQ_TEST_POSTGRES_DSN's server,
// or a skip.
func freshPostgres(t *testing.T) string {
	t.Helper()
	server := os.Getenv("AGENTRQ_TEST_POSTGRES_DSN")
	if server == "" {
		t.Skip("AGENTRQ_TEST_POSTGRES_DSN is not set")
	}
	admin := openPG(t, server)
	name := fmt.Sprintf("cluster_members_%d", time.Now().UnixNano())
	if _, err := admin.Exec("CREATE DATABASE " + name); err != nil {
		t.Fatalf("create database: %v", err)
	}
	t.Cleanup(func() { _, _ = admin.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)") })
	return server + " dbname=" + name
}

// membersPool opens a pool of its own on dsn.
func membersPool(t *testing.T, dsn string) *flakyDB {
	t.Helper()
	return &flakyDB{DB: openPG(t, dsn)}
}

// join is newMembership on pool, with no fencer.
func join(ctx context.Context, pool membersrepo.Pool, self entity.ClusterMember, t Timings, m Metrics) (*membership, error) {
	return newMembership(ctx, Params{Repository: membersrepo.New(pool), Self: self, Timings: t, Metrics: m, Fencer: noFencer})
}

// testMember is one instance's membership, as its own process would run
// it: its own pool, owned set and metrics.
type testMember struct {
	*membership
	pool    *flakyDB
	owned   ownedaccounts.Controller
	metrics *fakeMetrics
	log     *publishLog
	once    sync.Once
}

func (m *testMember) halt() { m.once.Do(m.Stop) }

// newMember builds id's membership on its own pool, not started.
func newMember(t *testing.T, dsn, id string, timings Timings) *testMember {
	t.Helper()
	owned := ownedaccounts.New(nil)
	metrics := newFakeMetrics()
	pool := membersPool(t, dsn)
	log := &publishLog{Repository: membersrepo.New(pool)}
	ms, err := newMembership(context.Background(), Params{Repository: log,
		Self: entity.ClusterMember{ID: id, UpstreamAddr: id + ":8080", InternalAddr: id + ":9090"}, Timings: timings, Metrics: metrics, Fencer: ownedFencer(owned)})
	if err != nil {
		t.Fatal(err)
	}
	return &testMember{membership: ms, pool: pool, owned: owned, metrics: metrics, log: log}
}

// publishLog is a repository that keeps, of each list inserted, whether its
// commit was answered. One that was not, as its publish ran out of time, may
// be stored all the same: Postgres commits it whoever still waits.
type publishLog struct {
	membersrepo.Repository
	// loseAnswer makes a commit that landed answer that it timed out.
	loseAnswer atomic.Bool

	mu                   sync.Mutex
	answered, unanswered []int64
}

func (p *publishLog) TryLock(ctx context.Context, quiet time.Duration) (membersrepo.Lock, error) {
	l, err := p.Repository.TryLock(ctx, quiet)
	if l == nil || err != nil {
		return nil, err
	}
	return &loggedLock{Lock: l, log: p}, nil
}

type loggedLock struct {
	membersrepo.Lock
	log *publishLog
}

func (l *loggedLock) Publish(ctx context.Context, fn func(membersrepo.PublishTx) error) error {
	var epoch int64
	err := l.Lock.Publish(ctx, func(tx membersrepo.PublishTx) error { return fn(&loggedTx{PublishTx: tx, epoch: &epoch}) })
	if err == nil && l.log.loseAnswer.Load() {
		err = context.DeadlineExceeded
	}
	l.log.mu.Lock()
	defer l.log.mu.Unlock()
	switch {
	case epoch == 0:
	case err == nil:
		l.log.answered = append(l.log.answered, epoch)
	default:
		l.log.unanswered = append(l.log.unanswered, epoch)
	}
	return err
}

type loggedTx struct {
	membersrepo.PublishTx
	epoch *int64
}

func (t *loggedTx) Insert(ctx context.Context, members []model.ClusterStoredMember, lead time.Duration) (int64, time.Time, error) {
	epoch, effective, err := t.PublishTx.Insert(ctx, members, lead)
	*t.epoch = epoch
	return epoch, effective, err
}

// startMember builds and starts id's membership, stopped at cleanup.
func startMember(t *testing.T, dsn, id string, timings Timings) *testMember {
	t.Helper()
	m := newMember(t, dsn, id, timings)
	m.Start()
	t.Cleanup(m.halt)
	return m
}

func waitMembers(t *testing.T, within time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(within)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("not within %s: %s", within, what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// stampOf is t on both clocks.
func stampOf(t time.Time) stamp { return stamp{t, bootclock.Since() - time.Since(t)} }

// waitFor waits for cond, named what, for as long as the test may run: a
// loaded machine only makes it slower, never a failure. What must happen
// in time is asserted on the times recorded, not on how soon a poll saw
// it.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline, ok := t.Deadline()
	if !ok {
		deadline = time.Now().Add(10 * time.Minute)
	}
	deadline = deadline.Add(-5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("not before the test's deadline: %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// dbClock is the database's clock against this one, from one read: a local
// moment l was, by the database's clock, between l+lo and l+hi.
func dbClock(t *testing.T, db *sql.DB) (lo, hi time.Duration) {
	t.Helper()
	sent := time.Now()
	var now time.Time
	if err := db.QueryRow(`SELECT now()`).Scan(&now); err != nil {
		t.Fatal(err)
	}
	received := time.Now()
	return now.Sub(received), now.Sub(sent)
}

// databaseNow is the database's now().
func databaseNow(t *testing.T, db *sql.DB) time.Time {
	t.Helper()
	var now time.Time
	if err := db.QueryRow(`SELECT now()`).Scan(&now); err != nil {
		t.Fatal(err)
	}
	return now
}

// tookAtMost fails when what, from from to to by the database's clock,
// took longer than limit: the bound a wait once had, asserted on when
// things happened rather than on when a poll saw them.
func tookAtMost(t *testing.T, what string, from, to time.Time, limit time.Duration) {
	t.Helper()
	if took := to.Sub(from); took > limit {
		t.Errorf("%s took %s, more than %s", what, took, limit)
	}
}

// firstList is the first list of lists, by epoch, after epoch since, that
// has: the one that brought a change.
func firstList(lists []storedList, since int64, has func(storedList) bool) (storedList, bool) {
	for _, l := range lists {
		if l.Epoch > since && has(l) {
			return l, true
		}
	}
	return storedList{}, false
}

// lastEpoch is the newest list's epoch, 0 for none.
func lastEpoch(t *testing.T, db *sql.DB) int64 {
	t.Helper()
	var epoch int64
	if err := db.QueryRow(`SELECT COALESCE(max(epoch), 0) FROM cluster_member_lists`).Scan(&epoch); err != nil {
		t.Fatal(err)
	}
	return epoch
}

// storedList is a row of cluster_member_lists as stored, every time the
// database's.
type storedList struct {
	Epoch                  int64
	Members                string
	EffectiveAt, Published time.Time
}

func readLists(t *testing.T, db *sql.DB) []storedList {
	t.Helper()
	rows, err := db.Query(`SELECT epoch, members::text, effective_at, published_at FROM cluster_member_lists ORDER BY epoch`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []storedList
	for rows.Next() {
		var l storedList
		if err := rows.Scan(&l.Epoch, &l.Members, &l.EffectiveAt, &l.Published); err != nil {
			t.Fatal(err)
		}
		out = append(out, l)
	}
	return out
}

// inForce is the list in force now, by the database's clock, as an
// instance reads it. A read that runs out of its call timeout, which a
// loaded machine makes, is made again.
func inForce(t *testing.T, m *testMember) *entity.ClusterMemberList {
	t.Helper()
	var current *entity.ClusterMemberList
	waitFor(t, "a read of the lists", func() bool {
		v, err := m.Members(context.Background())
		if err != nil && !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
		current = v.Current
		return err == nil
	})
	return current
}

// polledIDs is the ids of m's list in force, for a wait's condition, and
// whether it was read: a read that ran out of its call timeout, which a
// loaded machine makes, is not read, and the wait reads again; any other
// failure fails the test.
func polledIDs(t *testing.T, m *testMember) ([]string, bool) {
	t.Helper()
	v, err := m.Members(context.Background())
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, false
	}
	if err != nil {
		t.Fatal(err)
	}
	return ids(v.Current), true
}

func ids(l *entity.ClusterMemberList) []string {
	if l == nil {
		return nil
	}
	var out []string
	for _, m := range l.Members {
		out = append(out, m.ID)
	}
	return out
}

// lockHolders counts the sessions holding the members lock.
func lockHolders(t *testing.T, db *sql.DB) (int, []int) {
	t.Helper()
	key := membersLockKey
	rows, err := db.Query(`SELECT pid FROM pg_locks WHERE locktype = 'advisory' AND granted
AND database = (SELECT oid FROM pg_database WHERE datname = current_database())
AND classid = $1 AND objid = $2 AND objsubid = 1`, int64(uint32(key>>32)), int64(uint32(key)))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var pids []int
	for rows.Next() {
		var pid int
		if err := rows.Scan(&pid); err != nil {
			t.Fatal(err)
		}
		pids = append(pids, pid)
	}
	return len(pids), pids
}

func holders(members ...*testMember) []*testMember {
	var out []*testMember
	for _, m := range members {
		if m.holding.Load() {
			out = append(out, m)
		}
	}
	return out
}

// discardConn closes a session without pooling it, as the lock's is.
func discardConn(conn *sql.Conn) {
	_ = conn.Raw(func(any) error { return driver.ErrBadConn })
	_ = conn.Close()
}
