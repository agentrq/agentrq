// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/service/idgen"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

// fakeLeaseClock is a lease clock a test moves: the monotonic and the wall
// clock apart, as a suspended machine or a stepped clock moves them.
type fakeLeaseClock struct {
	mu   sync.Mutex
	mono time.Duration
	wall time.Time
}

func newFakeLeaseClock() *fakeLeaseClock {
	return &fakeLeaseClock{wall: time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)}
}

func (c *fakeLeaseClock) clock() leaseClock {
	return leaseClock{
		mono: func() time.Duration { c.mu.Lock(); defer c.mu.Unlock(); return c.mono },
		wall: func() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.wall },
	}
}

// advance moves both clocks by d.
func (c *fakeLeaseClock) advance(d time.Duration) { c.move(d, d) }

func (c *fakeLeaseClock) move(mono, wall time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.mono += mono
	c.wall = c.wall.Add(wall)
}

// leaseExec is a lease's database for renewals: each answers rows, or err.
type leaseExec struct {
	mu    sync.Mutex
	rows  int64
	err   error
	calls int
}

func (e *leaseExec) count() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.calls
}

func (e *leaseExec) ExecContext(context.Context, string, ...any) (sql.Result, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.calls++
	if e.err != nil {
		return nil, e.err
	}
	return driver.RowsAffected(e.rows), nil
}

func (e *leaseExec) QueryRowContext(context.Context, string, ...any) *sql.Row { return nil }

func (e *leaseExec) BeginTx(context.Context, *sql.TxOptions) (*sql.Tx, error) {
	return nil, errFlaky
}

func (e *leaseExec) Conn(context.Context) (*sql.Conn, error) { return nil, errFlaky }

// exitRecorder records the exit codes a lease asked for.
type exitRecorder struct {
	mu    sync.Mutex
	codes []int
}

func (r *exitRecorder) exit(code int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.codes = append(r.codes, code)
}

func (r *exitRecorder) got() []int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]int(nil), r.codes...)
}

// realTimings are the shipped periods, with a short Renew: NextID waits
// that long for a renewal.
var unitLeaseTimings = leaseTimings{TTL: 30 * time.Second, Renew: 20 * time.Millisecond, Margin: 5 * time.Second, Quarantine: 10 * time.Minute}

// heldLease is a lease that holds node 3 since now on c, renewing on db.
func heldLease(t *testing.T, db memberDB, c *fakeLeaseClock) (*nodeLease, *exitRecorder) {
	t.Helper()
	rec := &exitRecorder{}
	l := newNodeLease(db, "host-a", unitLeaseTimings, c.clock(), rec.exit)
	ids, err := idgen.New(3)
	if err != nil {
		t.Fatal(err)
	}
	l.node, l.sent = 3, c.clock().stamp()
	l.mint(ids)
	return l, rec
}

// refuses reports whether NextID refused, with errLeaseExpired.
func refuses(l *nodeLease) (refused bool) {
	defer func() {
		if r := recover(); r != nil {
			refused = r == errLeaseExpired
		}
	}()
	_ = l.NextID()
	return false
}

// The shipped periods: renewals well inside the TTL, minting stopping a
// margin before the database lets the lease lapse, and room for several
// failed renewals in between.
func TestDefaultLeaseTimings(t *testing.T) {
	d := defaultLeaseTimings
	if d.TTL != 30*time.Second || d.Renew != 3*time.Second || d.Margin != 5*time.Second || d.Quarantine != 10*time.Minute {
		t.Fatalf("timings = %+v", d)
	}
	if tries := (d.TTL - d.Margin) / d.Renew; tries < 5 {
		t.Errorf("only %d renewals fit before the deadline", tries)
	}
}

// Only 1-1023 ever reach idgen: 0 is unset, 1024 would mint node 0's ids.
func TestCheckLeasedNode(t *testing.T) {
	for _, tc := range []struct {
		n  int64
		ok bool
	}{{-1, false}, {0, false}, {1, true}, {512, true}, {1023, true}, {1024, false}, {1025, false}, {65536 + 1, false}} {
		got, err := checkLeasedNode(tc.n)
		switch {
		case tc.ok && (err != nil || int64(got) != tc.n):
			t.Errorf("%d: %d, %v", tc.n, got, err)
		case !tc.ok && (err == nil || !strings.Contains(err.Error(), "must be 1-1023")):
			t.Errorf("%d: no refusal, %v", tc.n, err)
		}
	}
}

// The holder is the instance id when set, else the host name.
func TestLeaseHolder(t *testing.T) {
	host := func() (string, error) { return " box-1 ", nil }
	if got, err := leaseHolder(ClusterConfig{InstanceID: " agentrq-3 "}, host); err != nil || got != "agentrq-3" {
		t.Errorf("instance id: %q, %v", got, err)
	}
	if got, err := leaseHolder(ClusterConfig{InstanceID: " "}, host); err != nil || got != "box-1" {
		t.Errorf("host name: %q, %v", got, err)
	}
	for _, broken := range []func() (string, error){
		func() (string, error) { return "", errors.New("uname: no") },
		func() (string, error) { return "  ", nil },
	} {
		if _, err := leaseHolder(ClusterConfig{}, broken); err == nil || !strings.Contains(err.Error(), "AGENTRQ_INSTANCE_ID") {
			t.Errorf("no host name: %v", err)
		}
	}
}

// The system clock reads both clocks, and time since a stamp only grows.
func TestSystemLeaseClock(t *testing.T) {
	c := systemLeaseClock()
	s := c.stamp()
	if s.wall.IsZero() || s.wall != s.wall.Round(0) {
		t.Errorf("wall = %v, want one with no monotonic reading", s.wall)
	}
	time.Sleep(5 * time.Millisecond)
	if d := c.since(s); d < 5*time.Millisecond {
		t.Errorf("since = %s", d)
	}
}

// Renewals that fail are counted and retried until the deadline, then the
// process exits; before it the instance mints as ever.
func TestLeaseRenewalsFailingUntilTheDeadlineExit(t *testing.T) {
	c := newFakeLeaseClock()
	db := &leaseExec{err: errors.New("connection refused")}
	l, rec := heldLease(t, db, c)
	ctx := context.Background()
	for range 8 {
		c.advance(3 * time.Second)
		if !l.renew(ctx) {
			t.Fatalf("stopped at %s, before the deadline", c.mono)
		}
		_ = l.NextID()
	}
	if got := l.failures.Load(); got != 8 || len(rec.got()) != 0 {
		t.Fatalf("%d failures, exits %v", got, rec.got())
	}
	c.advance(time.Second) // 25 s since the claim was sent
	if l.renew(ctx) {
		t.Fatal("renewing past the deadline")
	}
	if got := rec.got(); len(got) != 1 || got[0] != 1 {
		t.Errorf("exits = %v, want [1]", got)
	}
	if !refuses(l) {
		t.Error("NextID minted past the deadline")
	}
}

// A renewal that lands moves the deadline to its own send time plus the
// TTL less the margin.
func TestALeaseRenewalMovesTheDeadline(t *testing.T) {
	c := newFakeLeaseClock()
	db := &leaseExec{rows: 1}
	l, rec := heldLease(t, db, c)
	c.advance(20 * time.Second)
	if !l.renew(context.Background()) {
		t.Fatal("a renewal that landed stopped the lease")
	}
	c.advance(24 * time.Second)
	if refuses(l) {
		t.Error("refused 24 s after a renewal")
	}
	c.advance(time.Second)
	if !refuses(l) {
		t.Error("minted 25 s after a renewal")
	}
	if len(rec.got()) != 0 || l.failures.Load() != 0 {
		t.Errorf("exits %v, failures %d", rec.got(), l.failures.Load())
	}
}

// A process that was frozen, its machine suspended, wakes with the
// monotonic clock barely moved: the wall clock still tells it the deadline
// passed, and it mints nothing. A wall clock stepped back is caught by the
// monotonic one.
func TestAFrozenProcessWakingPastTheDeadlineMintsNothing(t *testing.T) {
	c := newFakeLeaseClock()
	l, _ := heldLease(t, &leaseExec{err: errors.New("down")}, c)
	c.move(time.Second, 26*time.Second)
	if !refuses(l) {
		t.Error("minted with the wall clock past the deadline")
	}

	c = newFakeLeaseClock()
	l, _ = heldLease(t, &leaseExec{err: errors.New("down")}, c)
	c.move(26*time.Second, -time.Hour)
	if !refuses(l) {
		t.Error("minted with the monotonic clock past the deadline")
	}
}

// Past the deadline, NextID waits for the renewal a waking process sends
// at once, and mints once it lands.
func TestNextIDWaitsForARenewal(t *testing.T) {
	c := newFakeLeaseClock()
	db := &leaseExec{rows: 1}
	l, _ := heldLease(t, db, c)
	l.t.Renew = 10 * time.Second
	c.advance(time.Minute)
	minted := make(chan int64)
	go func() { minted <- l.NextID() }()
	time.Sleep(20 * time.Millisecond)
	if !l.renew(context.Background()) {
		t.Fatal("renewal stopped")
	}
	select {
	case id := <-minted:
		if id == 0 {
			t.Error("minted 0")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("NextID still waiting after a renewal")
	}
}

// A renewal that finds the lease another token's exits at once.
func TestALostLeaseExits(t *testing.T) {
	c := newFakeLeaseClock()
	l, rec := heldLease(t, &leaseExec{rows: 0}, c)
	if l.renew(context.Background()) {
		t.Fatal("went on with a lost lease")
	}
	if got := rec.got(); len(got) != 1 || got[0] != 1 {
		t.Errorf("exits = %v, want [1]", got)
	}
	if l.failures.Load() != 0 {
		t.Error("a lost lease counted as a failed renewal")
	}
}

// A renewal cut short by the stop neither counts nor exits.
func TestARenewalStoppedAtShutdownIsNoFailure(t *testing.T) {
	c := newFakeLeaseClock()
	l, rec := heldLease(t, &leaseExec{err: context.Canceled}, c)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c.advance(time.Hour)
	if l.renew(ctx) {
		t.Error("went on after the stop")
	}
	if len(rec.got()) != 0 || l.failures.Load() != 0 {
		t.Errorf("exits %v, failures %d", rec.got(), l.failures.Load())
	}
}

// The renewal loop renews until release, which stops it, marks the lease
// released and stops minting; a release that fails leaves the lease to
// lapse, and still stops minting.
func TestTheLeaseLoopRenewsUntilRelease(t *testing.T) {
	c := newFakeLeaseClock()
	db := &leaseExec{rows: 1}
	l, rec := heldLease(t, db, c)
	l.start()
	waitUntil(t, "two renewals", func() bool { return db.count() >= 2 })
	before := db.count()
	l.release(context.Background())
	if db.count() != before+1 {
		t.Errorf("%d calls after release, want the release only", db.count()-before)
	}
	if !refuses(l) {
		t.Error("minted after release")
	}

	failing := &leaseExec{err: errors.New("down")}
	l, _ = heldLease(t, failing, c)
	l.release(context.Background())
	if !refuses(l) {
		t.Error("minted after a failed release")
	}
	if len(rec.got()) != 0 {
		t.Errorf("exits %v", rec.got())
	}
}

// The loop ends by itself when the lease is lost.
func TestTheLeaseLoopEndsOnALostLease(t *testing.T) {
	c := newFakeLeaseClock()
	db := &leaseExec{rows: 0}
	l, rec := heldLease(t, db, c)
	l.start()
	waitUntil(t, "the exit", func() bool { return len(rec.got()) == 1 })
	l.done.Wait()
	if db.count() != 1 {
		t.Errorf("%d renewals after the loss", db.count())
	}
}

// A claim whose transaction cannot begin fails the start.
func TestALeaseClaimThatCannotBeginFails(t *testing.T) {
	l := newNodeLease(&leaseExec{}, "host-a", unitLeaseTimings, newFakeLeaseClock().clock(), (&exitRecorder{}).exit)
	if err := l.claim(context.Background(), 0); !errors.Is(err, errFlaky) {
		t.Errorf("claim = %v", err)
	}
	if err := l.claim(context.Background(), 1024); err == nil || !strings.Contains(err.Error(), "must be 1-1023") {
		t.Errorf("configured 1024 = %v", err)
	}
}

// The lease's metrics: the node held, and failed renewals; none without a
// lease or a registry.
func TestNodeLeaseMetrics(t *testing.T) {
	c := newFakeLeaseClock()
	l, _ := heldLease(t, &leaseExec{err: errors.New("down")}, c)
	newClusterMetrics(nil).nodeLease(l)
	reg := prometheus.NewRegistry()
	m := newClusterMetrics(reg)
	m.nodeLease(nil)
	if n, _ := testutil.GatherAndCount(reg, "agentrq_cluster_node"); n != 0 {
		t.Fatalf("%d node gauges with no lease", n)
	}
	m.nodeLease(l)
	_ = l.renew(context.Background())
	if err := testutil.GatherAndCompare(reg, strings.NewReader(`
# HELP agentrq_cluster_node The idgen node number this instance holds in the database, leased or configured.
# TYPE agentrq_cluster_node gauge
agentrq_cluster_node 3
# HELP agentrq_cluster_node_lease_renewals_failed_total Renewals of this instance's node lease that failed. They are retried every 3 s; failing for 25 s, or finding the number held by another instance, the instance exits.
# TYPE agentrq_cluster_node_lease_renewals_failed_total counter
agentrq_cluster_node_lease_renewals_failed_total 1
`), "agentrq_cluster_node", "agentrq_cluster_node_lease_renewals_failed_total"); err != nil {
		t.Error(err)
	}
}

// A lease needs the Postgres pool.
func TestLeaseClusterNodeWithNoPool(t *testing.T) {
	if l, err := leaseClusterNode(context.Background(), invalidPool{}, ClusterConfig{InstanceID: "a"}, 0); l != nil || err == nil || !strings.Contains(err.Error(), "cluster: the node lease pool") {
		t.Errorf("lease %+v, %v", l, err)
	}
}
