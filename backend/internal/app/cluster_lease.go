// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
	zlog "github.com/rs/zerolog/log"
)

// Node leases, in cluster mode on Postgres. Every instance holds its idgen
// node number in cluster_node_leases, so no two live instances mint ids
// with the same one. With idgen.node unset an instance leases a number; set,
// it registers exactly that one, pinned, which leasing never picks. A lease
// is renewed every few seconds, and the instance mints no id once it could
// have expired. Every time in the table is the database's; the deadline is
// measured locally, from just before the last renewal that landed.

// leaseLockKey serializes claims, "agentrqn" in ASCII, taken for the claim's
// transaction. Like the other lock keys, it must never change.
const leaseLockKey int64 = 0x6167656e7472716e

// The numbers a lease may hold: monoflake keeps 10 bits, and 0 is unset.
const (
	leaseMinNode = 1
	leaseMaxNode = idgen.MaxNodes - 1
)

// nodeLeaseTable is where the numbers are held.
const nodeLeaseTable = "cluster_node_leases"

// The lease statements. Constant text; every value is a parameter.
const (
	// Logged: a Postgres crash must not forget who holds a number.
	sqlLeaseTable = `CREATE TABLE IF NOT EXISTS cluster_node_leases (
	node smallint PRIMARY KEY CHECK (node BETWEEN 1 AND 1023),
	holder text NOT NULL,
	token text NOT NULL,
	expires_at timestamptz NOT NULL,
	released_at timestamptz,
	pinned boolean NOT NULL DEFAULT false
)`
	sqlLeaseLock = `SELECT pg_advisory_xact_lock($1)`
	// In one row: this holder's own number, not pinned, one that lapsed
	// first, the most recent, and whether it is live; and a free number,
	// one never held first, then the one lapsed longest, past the
	// quarantine, never a pinned one. Either may be NULL.
	sqlLeaseCandidates = `WITH own AS (
	SELECT node, released_at IS NULL AND expires_at > now() AS live FROM cluster_node_leases
	WHERE holder = $1 AND NOT pinned ORDER BY live, expires_at DESC, node LIMIT 1
), free AS (
	SELECT s.n FROM generate_series(1, 1023) AS s(n)
	LEFT JOIN cluster_node_leases l ON l.node = s.n
	WHERE l.node IS NULL OR (NOT l.pinned AND l.expires_at <= now() - make_interval(secs => $2))
	ORDER BY l.node IS NOT NULL, l.expires_at, s.n LIMIT 1
)
SELECT (SELECT node FROM own), (SELECT live FROM own), (SELECT n FROM free)`
	// The one write that takes a number, and its guard: never a live lease,
	// and another holder's only after its quarantine.
	sqlLeaseClaim = `INSERT INTO cluster_node_leases (node, holder, token, expires_at, released_at, pinned)
VALUES ($1, $2, $3, now() + make_interval(secs => $4), NULL, $5)
ON CONFLICT (node) DO UPDATE SET holder = EXCLUDED.holder, token = EXCLUDED.token,
	expires_at = EXCLUDED.expires_at, released_at = NULL, pinned = EXCLUDED.pinned
WHERE cluster_node_leases.expires_at <= now()
	AND (cluster_node_leases.holder = EXCLUDED.holder OR cluster_node_leases.expires_at <= now() - make_interval(secs => $6))
RETURNING node`
	// Who holds a number, whether live, and from when another may take it.
	sqlLeaseRow = `SELECT holder, released_at IS NULL AND expires_at > now(), expires_at + make_interval(secs => $2)
FROM cluster_node_leases WHERE node = $1`
	sqlLeaseRenew = `UPDATE cluster_node_leases SET expires_at = now() + make_interval(secs => $3)
WHERE node = $1 AND token = $2 AND released_at IS NULL`
	sqlLeaseRelease = `UPDATE cluster_node_leases SET released_at = now(), expires_at = LEAST(expires_at, now())
WHERE node = $1 AND token = $2 AND released_at IS NULL`
)

// leaseTimings are the lease's periods; tests shorten them.
type leaseTimings struct {
	// TTL is how long a claim or renewal holds the number, by the
	// database's clock.
	TTL time.Duration
	// Renew is how often the holder renews, and each try's timeout.
	Renew time.Duration
	// Margin is taken off the TTL locally: the instance stops minting that
	// long before the database lets the lease lapse.
	Margin time.Duration
	// Quarantine is how long after a lease lapses another holder may take
	// its number.
	Quarantine time.Duration
}

// 30 s held, renewed every 3 s, minting stops 25 s after the last renewal
// was sent: about 22 s of Postgres unreachable cost nothing, and eight
// renewals in a row must fail before an instance exits. The quarantine
// covers a process frozen past its deadline and the clock skew between
// hosts many times over.
var defaultLeaseTimings = leaseTimings{
	TTL:        30 * time.Second,
	Renew:      3 * time.Second,
	Margin:     5 * time.Second,
	Quarantine: 10 * time.Minute,
}

// errLeaseExpired is NextID refusing: the lease could have lapsed.
var errLeaseExpired = errors.New("idgen: this instance's node lease could have expired: refusing to mint an id")

// leaseStamp is a moment read on both clocks.
type leaseStamp struct {
	mono time.Duration
	wall time.Time
}

// leaseClock reads the monotonic clock, which stops while the machine is
// suspended, and the wall clock, which does not. Elapsed time is the larger
// of the two, so a process paused with its VM, or a clock stepped back,
// never reads as earlier than it is.
type leaseClock struct {
	mono func() time.Duration
	wall func() time.Time
}

func systemLeaseClock() leaseClock {
	start := time.Now()
	return leaseClock{
		mono: func() time.Duration { return time.Since(start) },
		wall: func() time.Time { return time.Now().Round(0) },
	}
}

func (c leaseClock) stamp() leaseStamp {
	return leaseStamp{mono: c.mono(), wall: c.wall()}
}

func (c leaseClock) since(s leaseStamp) time.Duration {
	return max(c.mono()-s.mono, c.wall().Sub(s.wall))
}

// nodeLease is this instance's hold on its node number, and the id
// generator that mints only while the hold is sure.
type nodeLease struct {
	db     memberDB
	t      leaseTimings
	clock  leaseClock
	holder string
	token  string
	node   uint16
	pinned bool
	// exit ends the process: os.Exit, but for tests.
	exit func(code int)
	ids  idgen.Service

	mu sync.Mutex
	// sent is when the last renewal that landed was sent, or the claim.
	sent     leaseStamp
	released bool
	// renewed is closed, and replaced, by every renewal that lands.
	renewed chan struct{}

	failures atomic.Int64
	cancel   context.CancelFunc
	done     sync.WaitGroup
}

// leaseClusterNode holds this instance's node number in db: configured,
// when set, else leased. checkCluster demands Postgres, so only a database
// handed to New, in tests, can be another, and that runs without a lease,
// on the configured or derived node.
func leaseClusterNode(ctx context.Context, db dbconn.DBConn, cl ClusterConfig, configured uint16) (*nodeLease, error) {
	conn := db.Conn(ctx)
	if conn.Name() != "postgres" {
		zlog.Warn().Msg("[cluster] the database is not Postgres: this instance leases no node number")
		return nil, nil
	}
	sqlDB, err := conn.DB()
	if err != nil {
		return nil, fmt.Errorf("cluster: the node lease pool: %w", err)
	}
	holder, err := leaseHolder(cl, leaseHostname)
	if err != nil {
		return nil, err
	}
	l := newNodeLease(sqlDB, holder, defaultLeaseTimings, systemLeaseClock(), os.Exit)
	if err := l.claim(ctx, configured); err != nil {
		return nil, err
	}
	l.start()
	return l, nil
}

// leaseHostname is os.Hostname; a var so a test can fail it.
var leaseHostname = os.Hostname

// leaseHolder names this host in the table, so a restart gets its number
// back: cluster.instanceId when set, else the host name.
func leaseHolder(cl ClusterConfig, hostname func() (string, error)) (string, error) {
	if id := strings.TrimSpace(cl.InstanceID); id != "" {
		return id, nil
	}
	host, err := hostname()
	if err != nil || strings.TrimSpace(host) == "" {
		return "", fmt.Errorf("cluster: name this host for its node lease: set cluster.instanceId (AGENTRQ_INSTANCE_ID): %v", err)
	}
	return strings.TrimSpace(host), nil
}

func newNodeLease(db memberDB, holder string, t leaseTimings, clock leaseClock, exit func(int)) *nodeLease {
	return &nodeLease{db: db, t: t, clock: clock, holder: holder, token: rand.Text(), exit: exit, renewed: make(chan struct{})}
}

// checkLeasedNode is the last word on a number before idgen gets it.
func checkLeasedNode(n int64) (uint16, error) {
	if n < leaseMinNode || n > leaseMaxNode {
		return 0, fmt.Errorf("cluster: node number %d is out of range: it must be %d-%d", n, leaseMinNode, leaseMaxNode)
	}
	return uint16(n), nil
}

// claimOutcome is one claim try's result.
type claimOutcome int

const (
	claimed claimOutcome = iota
	// claimWait: this holder's own number is still live under another
	// token, as after a kill -9 restart within the TTL: try again.
	claimWait
)

// claim takes configured, when set, else a leased number. This holder's own live number is waited for up to TTL plus
// the margin; after that it belongs to a live sibling on the same host.
func (l *nodeLease) claim(ctx context.Context, configured uint16) error {
	if configured != 0 {
		if _, err := checkLeasedNode(int64(configured)); err != nil {
			return err
		}
	}
	start := l.clock.stamp()
	for {
		waiting := l.clock.since(start) < l.t.TTL+l.t.Margin
		sent := l.clock.stamp()
		node, outcome, err := l.try(ctx, configured, waiting)
		if err != nil {
			return err
		}
		if outcome == claimed {
			n, err := checkLeasedNode(node)
			if err != nil {
				return err
			}
			l.node, l.pinned, l.sent = n, configured != 0, sent
			zlog.Info().Uint16("node", n).Str("holder", l.holder).Bool("configured", l.pinned).Msg("[cluster] holding a node number")
			return nil
		}
		zlog.Info().Str("holder", l.holder).Msg("[cluster] this host's node number is still live: waiting for it to expire")
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(l.t.Renew):
		}
	}
}

// try is one claim, in one transaction under the lease lock.
func (l *nodeLease) try(ctx context.Context, configured uint16, waiting bool) (int64, claimOutcome, error) {
	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, fmt.Errorf("cluster: claim a node number: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, sqlLeaseLock, leaseLockKey); err != nil {
		return 0, 0, fmt.Errorf("cluster: claim a node number: %w", err)
	}
	var node int64
	var outcome claimOutcome
	if configured != 0 {
		node, outcome, err = l.tryConfigured(ctx, tx, int64(configured), waiting)
	} else {
		node, outcome, err = l.tryLeased(ctx, tx, waiting)
	}
	if err != nil || outcome != claimed {
		return 0, outcome, err
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, fmt.Errorf("cluster: claim a node number: %w", err)
	}
	return node, claimed, nil
}

// tryConfigured registers the configured number, refused while another
// holder has it live or in quarantine.
func (l *nodeLease) tryConfigured(ctx context.Context, tx *sql.Tx, node int64, waiting bool) (int64, claimOutcome, error) {
	got, err := l.write(ctx, tx, node, true)
	if err != nil || got {
		return node, claimed, err
	}
	var (
		holder string
		live   bool
		free   time.Time
	)
	if err := tx.QueryRowContext(ctx, sqlLeaseRow, node, l.t.Quarantine.Seconds()).Scan(&holder, &live, &free); err != nil {
		return 0, 0, fmt.Errorf("cluster: read node number %d: %w", node, err)
	}
	switch {
	case holder == l.holder && waiting:
		return 0, claimWait, nil
	case holder == l.holder:
		return 0, 0, fmt.Errorf("cluster: idgen.node (MONOFLAKE_NODE) %d is held by another live instance named %q, this instance's name: give each instance on this host its own cluster.instanceId (AGENTRQ_INSTANCE_ID)", node, holder)
	case live:
		return 0, 0, fmt.Errorf("cluster: idgen.node (MONOFLAKE_NODE) %d is held by the live instance %q: give every instance its own number, or leave it unset to lease one", node, holder)
	}
	return 0, 0, fmt.Errorf("cluster: idgen.node (MONOFLAKE_NODE) %d was held by %q until recently, and is free for another instance from %s: give this instance another number, or leave it unset to lease one", node, holder, free.UTC().Format(time.RFC3339))
}

// tryLeased takes this holder's own number back when it lapsed, else
// waits for it while waiting, else takes a free one.
func (l *nodeLease) tryLeased(ctx context.Context, tx *sql.Tx, waiting bool) (int64, claimOutcome, error) {
	var (
		own, free sql.NullInt64
		ownLive   sql.NullBool
	)
	if err := tx.QueryRowContext(ctx, sqlLeaseCandidates, l.holder, l.t.Quarantine.Seconds()).Scan(&own, &ownLive, &free); err != nil {
		return 0, 0, fmt.Errorf("cluster: pick a node number: %w", err)
	}
	switch {
	case own.Valid && !ownLive.Bool:
		return own.Int64, claimed, l.take(ctx, tx, own.Int64)
	case own.Valid && waiting:
		return 0, claimWait, nil
	case !free.Valid:
		return 0, 0, fmt.Errorf("cluster: no node number is free: all of %d-%d are held, pinned by a configured idgen.node, or released less than %s ago. Stop an instance, or wait for a released number", leaseMinNode, leaseMaxNode, l.t.Quarantine)
	}
	return free.Int64, claimed, l.take(ctx, tx, free.Int64)
}

// take is write for a number the candidates found free, which the lock
// keeps so: a refusal is an error.
func (l *nodeLease) take(ctx context.Context, tx *sql.Tx, node int64) error {
	got, err := l.write(ctx, tx, node, false)
	if err == nil && !got {
		err = fmt.Errorf("cluster: node number %d was refused while claimed", node)
	}
	return err
}

// write takes node for this lease, unless the guard in the statement
// refuses: got is false then.
func (l *nodeLease) write(ctx context.Context, tx *sql.Tx, node int64, pinned bool) (bool, error) {
	var got int64
	switch err := tx.QueryRowContext(ctx, sqlLeaseClaim, node, l.holder, l.token, l.t.TTL.Seconds(), pinned, l.t.Quarantine.Seconds()).Scan(&got); {
	case errors.Is(err, sql.ErrNoRows):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("cluster: claim node number %d: %w", node, err)
	}
	return true, nil
}

// mint makes ids, which must be for l.node, mint only while the lease is
// sure.
func (l *nodeLease) mint(ids idgen.Service) idgen.Service {
	l.ids = ids
	return l
}

// NextID mints an id, before the deadline only. Past it, it waits one
// renewal period for a renewal, which a process waking from a pause sends
// at once, and then refuses: a panic, which a request's recover turns
// into an error, as an id it might share with another instance is worse.
func (l *nodeLease) NextID() int64 {
	if !l.valid() {
		l.awaitRenewal()
		if !l.valid() {
			panic(errLeaseExpired)
		}
	}
	return l.ids.NextID()
}

// valid is whether the lease is surely still this instance's.
func (l *nodeLease) valid() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return !l.released && l.clock.since(l.sent) < l.t.TTL-l.t.Margin
}

func (l *nodeLease) awaitRenewal() {
	l.mu.Lock()
	renewed := l.renewed
	l.mu.Unlock()
	timer := time.NewTimer(l.t.Renew)
	defer timer.Stop()
	select {
	case <-renewed:
	case <-timer.C:
	}
}

// start renews every Renew until release.
func (l *nodeLease) start() {
	ctx, cancel := context.WithCancel(context.Background())
	l.cancel = cancel
	l.done.Add(1)
	go func() {
		defer l.done.Done()
		ticker := time.NewTicker(l.t.Renew)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			if !l.renew(ctx) {
				return
			}
		}
	}()
}

// renew extends the lease, and reports whether to go on. It exits the
// process when the lease is no longer this instance's, or when renewals
// failed until the deadline: another instance may take the number then.
func (l *nodeLease) renew(ctx context.Context) bool {
	sent := l.clock.stamp()
	tryCtx, cancel := context.WithTimeout(ctx, l.t.Renew)
	defer cancel()
	res, err := l.db.ExecContext(tryCtx, sqlLeaseRenew, int64(l.node), l.token, l.t.TTL.Seconds())
	var rows int64
	if err == nil {
		rows, err = res.RowsAffected()
	}
	switch {
	case ctx.Err() != nil:
		return false
	case err == nil && rows == 0:
		l.exit1("[cluster] this instance's node number is no longer its own: another instance holds it, so this one stops before minting an id it would share")
		return false
	case err == nil:
		l.mu.Lock()
		l.sent = sent
		close(l.renewed)
		l.renewed = make(chan struct{})
		l.mu.Unlock()
		return true
	}
	l.failures.Add(1)
	zlog.Warn().Err(err).Uint16("node", l.node).Msg("[cluster] a node lease renewal failed")
	if !l.valid() {
		l.exit1("[cluster] node lease renewals failed until its deadline: another instance may take this node number now, so this one stops")
		return false
	}
	return true
}

func (l *nodeLease) exit1(msg string) {
	zlog.Error().Uint16("node", l.node).Str("holder", l.holder).Msg(msg)
	l.exit(1)
}

// release stops renewing, marks the lease released, so this host gets it
// back at once, and stops minting. Other holders still wait the quarantine.
func (l *nodeLease) release(ctx context.Context) {
	if l.cancel != nil {
		l.cancel()
		l.done.Wait()
	}
	l.mu.Lock()
	l.released = true
	l.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, l.t.Renew)
	defer cancel()
	if _, err := l.db.ExecContext(ctx, sqlLeaseRelease, int64(l.node), l.token); err != nil {
		zlog.Warn().Err(err).Uint16("node", l.node).Msg("[cluster] release the node number: it lapses by itself")
		return
	}
	zlog.Info().Uint16("node", l.node).Msg("[cluster] released the node number")
}
