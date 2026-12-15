// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/ownedaccounts"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

// fastMembers are membership's periods shortened for tests; the ratios
// between them are the real ones'.
var fastMembers = membersTimings{
	Tick:       50 * time.Millisecond,
	Live:       400 * time.Millisecond,
	Lead:       600 * time.Millisecond,
	FenceAfter: 400 * time.Millisecond,
	Cleanup:    time.Hour,
	Stale:      time.Minute,
}

var errFlaky = errors.New("flaky: refused")

// flakyDB is a membership pool whose calls fail on demand.
type flakyDB struct {
	*sql.DB
	failExec, failQuery, failBegin, failConn atomic.Bool
	// oldServer makes the server version read say Postgres 13.
	oldServer atomic.Bool
}

func (f *flakyDB) ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error) {
	if f.failExec.Load() {
		return nil, errFlaky
	}
	return f.DB.ExecContext(ctx, q, args...)
}

func (f *flakyDB) QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row {
	if f.failQuery.Load() {
		done, cancel := context.WithCancel(ctx)
		cancel()
		return f.DB.QueryRowContext(done, q, args...)
	}
	if q == sqlMembersServerVersion && f.oldServer.Load() {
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

// testMember is one instance's membership, as its own process would run
// it: its own pool, owned set and metrics.
type testMember struct {
	*membership
	pool  *flakyDB
	owned ownedaccounts.Controller
	reg   *prometheus.Registry
	once  sync.Once
}

func (m *testMember) halt() { m.once.Do(m.stop) }

func (m *testMember) fences(reason string) float64 {
	return testutil.ToFloat64(m.metrics.fences.WithLabelValues(reason))
}

// membersPool opens a pool of its own on dsn.
func membersPool(t *testing.T, dsn string) *flakyDB {
	t.Helper()
	db, err := openPostgres(t, dsn).DB()
	if err != nil {
		t.Fatal(err)
	}
	return &flakyDB{DB: db}
}

// newMember builds id's membership on its own pool, not started.
func newMember(t *testing.T, dsn, id string, timings membersTimings) *testMember {
	t.Helper()
	owned := ownedaccounts.New(nil)
	reg := prometheus.NewRegistry()
	pool := membersPool(t, dsn)
	ms, err := newMembership(context.Background(), pool, entity.ClusterMember{ID: id, UpstreamAddr: id + ":8080", InternalAddr: id + ":9090"},
		timings, newClusterMetrics(reg), func() { owned.Fence() }, owned.Unfence)
	if err != nil {
		t.Fatal(err)
	}
	return &testMember{membership: ms, pool: pool, owned: owned, reg: reg}
}

// startMember builds and starts id's membership, stopped at cleanup.
func startMember(t *testing.T, dsn, id string, timings membersTimings) *testMember {
	t.Helper()
	m := newMember(t, dsn, id, timings)
	m.start()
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
// instance reads it.
func inForce(t *testing.T, m *testMember) *entity.ClusterMemberList {
	t.Helper()
	v, err := m.members(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return v.Current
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

// The table lock is the migration lock, so a start never migrates and
// creates the tables at once.
func TestMembersSchemaLockIsTheMigrationLock(t *testing.T) {
	if !strings.Contains(sqlMembersSchemaLock, "("+strconv.FormatInt(migrationLockKey, 10)+")") {
		t.Errorf("schema lock %q is not the migration lock %d", sqlMembersSchemaLock, migrationLockKey)
	}
}

// Exactly one instance holds the lock; when it dies, another takes over
// within two seconds, at the real tick.
func TestMembersOneHolderAndTakeover(t *testing.T) {
	dsn := freshPostgres(t)
	timings := defaultMembersTimings
	a, b, c := startMember(t, dsn, "a", timings), startMember(t, dsn, "b", timings), startMember(t, dsn, "c", timings)
	waitMembers(t, 2*time.Second, "one holder", func() bool { return len(holders(a, b, c)) == 1 })
	if n, _ := lockHolders(t, a.pool.DB); n != 1 {
		t.Fatalf("%d sessions hold the lock", n)
	}
	time.Sleep(1500 * time.Millisecond)
	if h := holders(a, b, c); len(h) != 1 {
		t.Fatalf("%d holders after more tries", len(h))
	}

	// The holder stops: its session ends, and another takes the lock.
	old := holders(a, b, c)[0]
	old.halt()
	stopped := time.Now()
	rest := slices.DeleteFunc([]*testMember{a, b, c}, func(m *testMember) bool { return m == old })
	waitMembers(t, 2*time.Second, "a takeover", func() bool { return len(holders(rest...)) == 1 })
	t.Logf("taken over in %s", time.Since(stopped))

	// The new holder's session is killed, as a crash would end it: it lets
	// go at its next try, and one of the two holds the lock again.
	_, pids := lockHolders(t, a.pool.DB)
	if _, err := a.pool.Exec(`SELECT pg_terminate_backend($1)`, pids[0]); err != nil {
		t.Fatal(err)
	}
	killed := time.Now()
	waitMembers(t, 2*time.Second, "a holder after the kill", func() bool {
		n, p := lockHolders(t, a.pool.DB)
		return n == 1 && p[0] != pids[0] && len(holders(rest...)) == 1
	})
	t.Logf("held again in %s", time.Since(killed))
}

// The list follows the live set: an instance that stops beating, or
// drains, leaves the next list, which takes effect Lead after it is
// published; a new one joins; and no published list ever changes.
func TestMembersListFollowsTheLiveSet(t *testing.T) {
	dsn := freshPostgres(t)
	a, b, c := startMember(t, dsn, "a", fastMembers), startMember(t, dsn, "b", fastMembers), startMember(t, dsn, "c", fastMembers)
	all := []*testMember{a, b, c}
	waitMembers(t, 3*time.Second, "a, b and c in force", func() bool { return slices.Equal(ids(inForce(t, a)), []string{"a", "b", "c"}) })
	for _, m := range all {
		waitMembers(t, time.Second, m.self.ID+" serving", func() bool { return !m.fenced.Load() })
	}
	db := a.pool.DB
	before := readLists(t, db)

	// The one that stops beating is not the holder, which would take its
	// lists with it.
	quiet := c
	if c.holding.Load() {
		quiet, b = b, c
	}
	quiet.halt()
	stopped := time.Now()
	var without storedList
	waitMembers(t, 3*time.Second, quiet.self.ID+" out of a published list", func() bool {
		lists := readLists(t, db)
		without = lists[len(lists)-1]
		return !strings.Contains(without.Members, `"`+quiet.self.ID+`"`)
	})
	if lead := without.EffectiveAt.Sub(without.Published); lead != fastMembers.Lead {
		t.Errorf("published %s ahead, want %s", lead, fastMembers.Lead)
	}
	var lastSeen time.Time
	if err := db.QueryRow(`SELECT last_seen FROM cluster_instances WHERE instance_id = $1`, quiet.self.ID).Scan(&lastSeen); err != nil {
		t.Fatal(err)
	}
	if since := without.Published.Sub(lastSeen); since < fastMembers.Live {
		t.Errorf("left out %s after its last beat, before %s", since, fastMembers.Live)
	}
	t.Logf("left out of a published list %s after it stopped", time.Since(stopped))
	if got := ids(inForce(t, a)); !slices.Contains(got, quiet.self.ID) && time.Now().Before(without.EffectiveAt.Add(-50*time.Millisecond)) {
		t.Errorf("the list without it is in force early: %v", got)
	}
	waitMembers(t, 2*time.Second, "the list without it in force", func() bool { return !slices.Contains(ids(inForce(t, a)), quiet.self.ID) })

	// A draining instance beats on, and leaves the list.
	b.drain(context.Background())
	var draining bool
	if err := db.QueryRow(`SELECT draining FROM cluster_instances WHERE instance_id = $1`, b.self.ID).Scan(&draining); err != nil || !draining {
		t.Fatalf("draining = %v, %v", draining, err)
	}
	waitMembers(t, 3*time.Second, "only a in force", func() bool { return slices.Equal(ids(inForce(t, a)), []string{"a"}) })
	if err := db.QueryRow(`SELECT draining FROM cluster_instances WHERE instance_id = $1 AND last_seen > now() - interval '1 second'`, b.self.ID).Scan(&draining); err != nil || !draining {
		t.Errorf("a draining instance stopped beating: %v, %v", draining, err)
	}

	// A new instance joins.
	d := startMember(t, dsn, "d", fastMembers)
	waitMembers(t, 3*time.Second, "a and d in force", func() bool { return slices.Equal(ids(inForce(t, a)), []string{"a", "d"}) })
	waitMembers(t, time.Second, "d serving", func() bool { return !d.fenced.Load() })

	// Every list read before is still there as it was, the numbers follow
	// one another, and each took effect Lead after its publication.
	after := readLists(t, db)
	for i, l := range before {
		if after[i] != l {
			t.Errorf("list %d changed: %+v, then %+v", l.Epoch, l, after[i])
		}
	}
	for i, l := range after {
		if l.Epoch != int64(i+1) || l.EffectiveAt.Sub(l.Published) != fastMembers.Lead {
			t.Errorf("list %d: %+v", i, l)
		}
		if i > 0 && !l.Published.After(after[i-1].EffectiveAt) && !l.Published.Equal(after[i-1].EffectiveAt) {
			t.Errorf("list %d published while %d waited", l.Epoch, after[i-1].Epoch)
		}
	}
	if n := testutil.ToFloat64(a.metrics.publishes) + testutil.ToFloat64(b.metrics.publishes) + testutil.ToFloat64(c.metrics.publishes) + testutil.ToFloat64(d.metrics.publishes); int(n) != len(after) {
		t.Errorf("publishes counted %v, lists %d", n, len(after))
	}
	if ok := testutil.ToFloat64(a.metrics.heartbeats.WithLabelValues("ok")); ok < 10 {
		t.Errorf("a's beats counted %v", ok)
	}
}

// An instance the list in force leaves out fences at the list's time:
// its owned set empties and stays empty, and it serves again once listed.
func TestMembersFenceAtTheSwitch(t *testing.T) {
	dsn := freshPostgres(t)
	a, b := startMember(t, dsn, "a", fastMembers), startMember(t, dsn, "b", fastMembers)
	waitMembers(t, 3*time.Second, "a and b in force", func() bool { return slices.Equal(ids(inForce(t, a)), []string{"a", "b"}) })
	waitMembers(t, time.Second, "b serving", func() bool { return !b.fenced.Load() })
	b.owned.Record(42)
	if !b.owned.Owns(42) {
		t.Fatal("b did not record an account")
	}
	if got := b.fences(fenceNotListed); got != 0 {
		t.Fatalf("fences before = %v", got)
	}

	b.drain(context.Background())
	var next storedList
	waitMembers(t, 3*time.Second, "a list without b", func() bool {
		lists := readLists(t, a.pool.DB)
		next = lists[len(lists)-1]
		return strings.Contains(next.Members, `"a"`) && !strings.Contains(next.Members, `"b"`)
	})
	waitMembers(t, 2*time.Second, "b fenced", func() bool { return b.fenced.Load() })
	var secs float64
	if err := a.pool.QueryRow(`SELECT EXTRACT(EPOCH FROM ($1::timestamptz - now()))::float8`, next.EffectiveAt).Scan(&secs); err != nil {
		t.Fatal(err)
	}
	early := time.Duration(secs * float64(time.Second))
	// Fenced at the switch or a read's time before it, never after: the
	// list is in force no later than a tick after the fence.
	if early > 2*fastMembers.Tick || early < -2*fastMembers.Tick {
		t.Errorf("fenced %s before the switch", early)
	}
	if b.owned.Owns(42) || b.owned.Len() != 0 {
		t.Error("a fenced instance still owns its account")
	}
	b.owned.Record(7)
	if b.owned.Len() != 0 {
		t.Error("a fenced instance recorded an account")
	}
	if got := b.fences(fenceNotListed); got != 1 {
		t.Errorf("fences{not_listed} = %v", got)
	}
	if got := testutil.ToFloat64(b.metrics.fencedGauge); got != 1 {
		t.Errorf("fenced gauge = %v", got)
	}

	// Back from draining, b is listed again, and serves once that list is
	// in force.
	b.draining.Store(false)
	waitMembers(t, 3*time.Second, "b serving again", func() bool { return !b.fenced.Load() })
	if !slices.Contains(ids(inForce(t, a)), "b") {
		t.Error("b serves outside the list in force")
	}
	b.owned.Record(7)
	if !b.owned.Owns(7) || testutil.ToFloat64(b.metrics.fencedGauge) != 0 {
		t.Error("b does not record again")
	}
}

// An instance whose beats fail for FenceAfter fences, though the list in
// force still names it, and serves again once its beats land.
func TestMembersFenceWhenBeatsFail(t *testing.T) {
	dsn := freshPostgres(t)
	timings := fastMembers
	timings.FenceAfter = defaultMembersTimings.FenceAfter
	a := startMember(t, dsn, "a", timings)
	b := startMember(t, dsn, "b", timings)
	waitMembers(t, 3*time.Second, "a and b serving", func() bool { return !a.fenced.Load() && !b.fenced.Load() })
	quiet := b
	if b.holding.Load() {
		quiet = a
	}
	quiet.owned.Record(42)
	quiet.pool.failExec.Store(true)
	failing := time.Now()
	time.Sleep(timings.FenceAfter - 500*time.Millisecond)
	if quiet.fenced.Load() {
		t.Fatalf("fenced %s after the beats began to fail", time.Since(failing))
	}
	waitMembers(t, time.Second, "fenced on failing beats", func() bool { return quiet.fenced.Load() })
	t.Logf("fenced %s after the beats began to fail", time.Since(failing))
	if quiet.owned.Len() != 0 || quiet.fences(fenceHeartbeat) != 1 {
		t.Errorf("owned %d, fences{heartbeat} %v", quiet.owned.Len(), quiet.fences(fenceHeartbeat))
	}
	if failed := testutil.ToFloat64(quiet.metrics.heartbeats.WithLabelValues("failed")); failed < 3 {
		t.Errorf("failed beats counted %v", failed)
	}
	quiet.pool.failExec.Store(false)
	waitMembers(t, 3*time.Second, "serving again", func() bool { return !quiet.fenced.Load() })
}

// The cleanup deletes the beats older than Stale and the lists before the
// one in force, and nothing else.
func TestMembersCleanupDeletesOnlyStaleRows(t *testing.T) {
	dsn := freshPostgres(t)
	timings := fastMembers
	timings.Stale = 2 * time.Second
	a := newMember(t, dsn, "a", timings)
	db := a.pool.DB
	if _, err := db.Exec(`INSERT INTO cluster_instances (instance_id, upstream_addr, internal_addr, started_at, last_seen) VALUES
('stale', 's:1', 's:2', now() - interval '1 hour', now() - interval '3 seconds'),
('quiet', 'q:1', 'q:2', now() - interval '1 hour', now() - interval '1 second')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO cluster_member_lists (epoch, members, effective_at, published_at) VALUES
(1, '[]', now() - interval '20 seconds', now() - interval '25 seconds'),
(2, '[]', now() - interval '10 seconds', now() - interval '15 seconds'),
(3, '[{"id": "a", "upstreamAddr": "a:8080", "internalAddr": "a:9090"}]', now() - interval '1 second', now() - interval '6 seconds'),
(4, '[{"id": "a", "upstreamAddr": "a:8080", "internalAddr": "a:9090"}, {"id": "quiet", "upstreamAddr": "q:1", "internalAddr": "q:2"}]', now() + interval '1 hour', now())`); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := a.beat(ctx); err != nil {
		t.Fatal(err)
	}
	a.lead(ctx)
	if !a.holding.Load() {
		t.Fatal("a did not take the lock")
	}
	var instances []string
	rows, err := db.Query(`SELECT instance_id FROM cluster_instances ORDER BY instance_id`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id string
		_ = rows.Scan(&id)
		instances = append(instances, id)
	}
	rows.Close()
	if !slices.Equal(instances, []string{"a", "quiet"}) {
		t.Errorf("instances left %v", instances)
	}
	var epochs []int64
	for _, l := range readLists(t, db) {
		epochs = append(epochs, l.Epoch)
	}
	if !slices.Equal(epochs, []int64{3, 4}) {
		t.Errorf("lists left %v", epochs)
	}
	// The next cleanup waits for Cleanup.
	if _, err := db.Exec(`UPDATE cluster_instances SET last_seen = now() - interval '1 hour' WHERE instance_id = 'quiet'`); err != nil {
		t.Fatal(err)
	}
	a.lead(ctx)
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM cluster_instances WHERE instance_id = 'quiet'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("cleaned up before Cleanup passed: %d", n)
	}
	a.dropLock(nil)
}

// members reads the database's clock, the newest list in force and the
// earliest waiting one.
func TestMembersAnswersCurrentAndNext(t *testing.T) {
	dsn := freshPostgres(t)
	a := newMember(t, dsn, "a", fastMembers)
	ctx := context.Background()
	v, err := a.members(ctx)
	if err != nil || v.Current != nil || v.Next != nil || v.Now.IsZero() {
		t.Fatalf("no lists: %+v, %v", v, err)
	}
	var dbNow time.Time
	if err := a.pool.QueryRow(`SELECT now()`).Scan(&dbNow); err != nil {
		t.Fatal(err)
	}
	if d := dbNow.Sub(v.Now); d < 0 || d > time.Second {
		t.Errorf("now %s is not the database's %s", v.Now, dbNow)
	}
	if _, err := a.pool.Exec(`INSERT INTO cluster_member_lists (epoch, members, effective_at, published_at) VALUES
(1, '[{"id": "x", "upstreamAddr": "x:1", "internalAddr": "x:2"}]', now() - interval '9 seconds', now() - interval '14 seconds'),
(2, '[{"id": "a", "upstreamAddr": "a:8080", "internalAddr": "a:9090"}, {"id": "x", "upstreamAddr": "x:1", "internalAddr": "x:2"}]', now() - interval '1 second', now() - interval '6 seconds'),
(3, '[{"id": "a", "upstreamAddr": "a:8080", "internalAddr": "a:9090"}]', now() + interval '1 hour', now())`); err != nil {
		t.Fatal(err)
	}
	if v, err = a.members(ctx); err != nil {
		t.Fatal(err)
	}
	want := &entity.ClusterMemberList{Epoch: 2, EffectiveAt: v.Current.EffectiveAt, Members: []entity.ClusterMember{{ID: "a", UpstreamAddr: "a:8080", InternalAddr: "a:9090"}, {ID: "x", UpstreamAddr: "x:1", InternalAddr: "x:2"}}}
	if v.Current.Epoch != want.Epoch || !slices.Equal(v.Current.Members, want.Members) || v.Next.Epoch != 3 || !slices.Equal(ids(v.Next), []string{"a"}) {
		t.Errorf("current %+v, next %+v", v.Current, v.Next)
	}
	if d := v.Next.EffectiveAt.Sub(v.Now); d < 59*time.Minute || d > time.Hour {
		t.Errorf("next is %s ahead", d)
	}

	// A list that cannot be read fails the read, current or next.
	if _, err := a.pool.Exec(`UPDATE cluster_member_lists SET members = '{"id": "a"}' WHERE epoch = 3`); err != nil {
		t.Fatal(err)
	}
	if _, err := a.members(ctx); err == nil || !strings.Contains(err.Error(), "list 3") {
		t.Errorf("a broken next: %v", err)
	}
	if _, err := a.pool.Exec(`UPDATE cluster_member_lists SET members = '{"id": "a"}' WHERE epoch = 2`); err != nil {
		t.Fatal(err)
	}
	if _, err := a.members(ctx); err == nil || !strings.Contains(err.Error(), "list 2") {
		t.Errorf("a broken current: %v", err)
	}
	a.pool.failQuery.Store(true)
	if _, err := a.members(ctx); err == nil {
		t.Error("a failed read answered")
	}
}

// judge times a fence by the database's clock: the distance from its now
// to the waiting list's time, less the read's own time, whatever the
// local clock says.
func TestMembersJudgeUsesTheDatabaseClock(t *testing.T) {
	fences, unfences := 0, 0
	var mu sync.Mutex
	ms := &membership{self: entity.ClusterMember{ID: "a"}, metrics: newClusterMetrics(prometheus.NewRegistry()),
		onFence:   func() { mu.Lock(); fences++; mu.Unlock() },
		onUnfence: func() { mu.Lock(); unfences++; mu.Unlock() }}
	ms.fenced.Store(true)
	count := func() (int, int) { mu.Lock(); defer mu.Unlock(); return fences, unfences }
	list := func(epoch int64, at time.Time, ids ...string) *entity.ClusterMemberList {
		l := &entity.ClusterMemberList{Epoch: epoch, EffectiveAt: at}
		for _, id := range ids {
			l.Members = append(l.Members, entity.ClusterMember{ID: id})
		}
		return l
	}
	// The database's clock is a quarter century behind this one.
	dbNow := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)

	ms.judge(entity.ClusterMembers{Now: dbNow, Current: list(1, dbNow, "a")}, 0)
	if f, u := count(); ms.fenced.Load() || f != 0 || u != 1 {
		t.Fatalf("listed: fenced %v, %d fences, %d unfences", ms.fenced.Load(), f, u)
	}

	// The next list leaves it out 300 ms ahead; the read took 100 ms.
	armed := time.Now()
	ms.judge(entity.ClusterMembers{Now: dbNow, Current: list(1, dbNow, "a"), Next: list(2, dbNow.Add(300*time.Millisecond), "b")}, 100*time.Millisecond)
	// The same list again keeps the timer.
	ms.judge(entity.ClusterMembers{Now: dbNow.Add(50 * time.Millisecond), Current: list(1, dbNow, "a"), Next: list(2, dbNow.Add(300*time.Millisecond), "b")}, 0)
	waitMembers(t, time.Second, "the switch", func() bool { return ms.fenced.Load() })
	if took := time.Since(armed); took < 190*time.Millisecond || took > 400*time.Millisecond {
		t.Errorf("fenced %s after the read, want 200 ms", took)
	}
	if f, _ := count(); f != 1 || testutil.ToFloat64(ms.metrics.fences.WithLabelValues(fenceNotListed)) != 1 {
		t.Errorf("%d fences", f)
	}

	// A list in force that names it unfences it; one waiting that names it
	// too disarms nothing armed.
	ms.judge(entity.ClusterMembers{Now: dbNow, Current: list(3, dbNow, "a"), Next: list(4, dbNow.Add(time.Hour), "a")}, 0)
	if ms.fenced.Load() || ms.armed != 0 {
		t.Fatalf("fenced %v, armed %d", ms.fenced.Load(), ms.armed)
	}

	// A timer disarmed by a later read never fences.
	ms.judge(entity.ClusterMembers{Now: dbNow, Current: list(3, dbNow, "a"), Next: list(5, dbNow.Add(100*time.Millisecond), "b")}, 0)
	ms.judge(entity.ClusterMembers{Now: dbNow, Current: list(3, dbNow, "a"), Next: list(6, dbNow.Add(time.Hour), "a", "b")}, 0)
	time.Sleep(200 * time.Millisecond)
	if ms.fenced.Load() {
		t.Error("a disarmed switch fenced")
	}
	// One that fires after another was armed does nothing either.
	ms.judge(entity.ClusterMembers{Now: dbNow, Current: list(3, dbNow, "a"), Next: list(7, dbNow.Add(time.Hour), "b")}, 0)
	stale := ms.switchAt
	ms.judge(entity.ClusterMembers{Now: dbNow, Current: list(3, dbNow, "a"), Next: list(8, dbNow.Add(time.Hour), "b")}, 0)
	stale.Reset(0)
	time.Sleep(50 * time.Millisecond)
	if ms.fenced.Load() || ms.armed != 8 {
		t.Errorf("a replaced timer fenced: %v, armed %d", ms.fenced.Load(), ms.armed)
	}

	// No list in force, or one without it, fences at once; a waiting list
	// that names it arms its unfence.
	ms.judge(entity.ClusterMembers{Now: dbNow, Next: list(9, dbNow.Add(time.Hour), "a")}, 0)
	if !ms.fenced.Load() || ms.armed != 9 {
		t.Errorf("no list in force: fenced %v, armed %d", ms.fenced.Load(), ms.armed)
	}
	ms.judge(entity.ClusterMembers{Now: dbNow, Current: list(9, dbNow, "b")}, 0)
	if f, _ := count(); f != 2 {
		t.Errorf("a fenced instance fenced again: %d", f)
	}
}

// A fenced instance that the waiting list names serves from that list's
// time, measured from the database's now, never before it, whatever the
// read took; the heartbeat watchdog disarms it.
func TestMembersUnfenceAtTheSwitch(t *testing.T) {
	ms := &membership{self: entity.ClusterMember{ID: "a"}, metrics: newClusterMetrics(prometheus.NewRegistry()), onFence: func() {}, onUnfence: func() {}}
	ms.fenced.Store(true)
	armedNow := func() int64 { ms.mu.Lock(); defer ms.mu.Unlock(); return ms.armed }
	dbNow := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	cur := &entity.ClusterMemberList{Epoch: 1, EffectiveAt: dbNow, Members: []entity.ClusterMember{{ID: "b"}}}
	next := func(epoch int64, in time.Duration) *entity.ClusterMemberList {
		return &entity.ClusterMemberList{Epoch: epoch, EffectiveAt: dbNow.Add(in), Members: []entity.ClusterMember{{ID: "a"}, {ID: "b"}}}
	}
	armed := time.Now()
	// The read took 100 ms: the unfence still waits the whole 300.
	ms.judge(entity.ClusterMembers{Now: dbNow, Current: cur, Next: next(2, 300*time.Millisecond)}, 100*time.Millisecond)
	if !ms.fenced.Load() || armedNow() != 2 {
		t.Fatalf("fenced %v, armed %d", ms.fenced.Load(), armedNow())
	}
	waitMembers(t, time.Second, "the switch", func() bool { return !ms.fenced.Load() })
	if took := time.Since(armed); took < 300*time.Millisecond {
		t.Errorf("unfenced %s after the read, before the switch", took)
	}

	// Armed again, the watchdog fences and disarms it: it never unfences.
	ms.fence(fenceHeartbeat)
	ms.judge(entity.ClusterMembers{Now: dbNow, Current: cur, Next: next(3, 100*time.Millisecond)}, 0)
	ms.fence(fenceHeartbeat)
	time.Sleep(200 * time.Millisecond)
	if !ms.fenced.Load() || armedNow() != 0 {
		t.Errorf("unfenced while the beats fail: fenced %v, armed %d", ms.fenced.Load(), armedNow())
	}
}

// Each failure on the way to a list, or to the lock, lets go of the lock
// and publishes nothing.
func TestMembersFailuresDropTheLock(t *testing.T) {
	dsn := freshPostgres(t)
	a := newMember(t, dsn, "a", fastMembers)
	ctx := context.Background()
	db := a.pool.DB
	exec := func(q string) {
		t.Helper()
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	lists := func() int { return len(readLists(t, db)) }

	// No session, or one that cannot lock: no lock.
	a.pool.failConn.Store(true)
	a.lead(ctx)
	a.pool.failConn.Store(false)
	if a.holding.Load() {
		t.Fatal("held without a session")
	}
	other, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, membersLockKey); err != nil {
		t.Fatal(err)
	}
	a.lead(ctx)
	if a.holding.Load() {
		t.Fatal("held a lock another session holds")
	}
	discard(other)

	// failing runs one lead with the database broken by q, undone by undo:
	// it must let go of the lock and publish nothing.
	failing := func(name, q, undo string) {
		t.Helper()
		if err := a.beat(ctx); err != nil {
			t.Fatal(err)
		}
		was := lists()
		exec(q)
		a.lead(ctx)
		exec(undo)
		if a.holding.Load() || lists() != was {
			t.Errorf("%s: holding %v, lists %d then %d", name, a.holding.Load(), was, lists())
		}
		a.dropLock(nil)
	}
	failing("the newest list unreadable", `ALTER TABLE cluster_member_lists RENAME TO cml`, `ALTER TABLE cml RENAME TO cluster_member_lists`)
	failing("the live set unreadable", `ALTER TABLE cluster_instances RENAME COLUMN upstream_addr TO up`, `ALTER TABLE cluster_instances RENAME COLUMN up TO upstream_addr`)
	exec(`ALTER TABLE cluster_instances ALTER upstream_addr DROP NOT NULL`)
	failing("a live row unreadable", `INSERT INTO cluster_instances (instance_id, upstream_addr, internal_addr, started_at, last_seen) VALUES ('n', NULL, 'n:2', now(), now() + interval '1 hour')`, `DELETE FROM cluster_instances WHERE instance_id = 'n'`)
	exec(`CREATE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN RAISE EXCEPTION 'refused'; END$$`)
	failing("the insert refused", `CREATE TRIGGER refuse BEFORE INSERT ON cluster_member_lists FOR EACH ROW EXECUTE FUNCTION refuse()`, `DROP TRIGGER refuse ON cluster_member_lists`)
	failing("the commit refused", `CREATE CONSTRAINT TRIGGER refuse AFTER INSERT ON cluster_member_lists DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION refuse()`, `DROP TRIGGER refuse ON cluster_member_lists`)

	// A first list, then a broken newest one.
	a.lead(ctx)
	if !a.holding.Load() || lists() != 1 {
		t.Fatalf("no first list: holding %v, %d lists", a.holding.Load(), lists())
	}
	exec(`UPDATE cluster_member_lists SET effective_at = now() - interval '1 second'`)
	a.dropLock(nil)
	failing("the newest list broken", `UPDATE cluster_member_lists SET members = '{}'`, `UPDATE cluster_member_lists SET members = '[]'`)

	// The cleanup's deletes, each refused.
	cleanup := func(name, q, undo string) {
		t.Helper()
		a.lead(ctx)
		if !a.holding.Load() {
			t.Fatalf("%s: no lock", name)
		}
		exec(q)
		a.lastCleanup = time.Time{}
		a.lead(ctx)
		exec(undo)
		if a.holding.Load() {
			t.Errorf("%s: still holding", name)
		}
	}
	cleanup("the beats' delete refused", `CREATE TRIGGER refuse BEFORE DELETE ON cluster_instances FOR EACH STATEMENT EXECUTE FUNCTION refuse()`, `DROP TRIGGER refuse ON cluster_instances`)
	cleanup("the lists' delete refused", `CREATE TRIGGER refuse BEFORE DELETE ON cluster_member_lists FOR EACH STATEMENT EXECUTE FUNCTION refuse()`, `DROP TRIGGER refuse ON cluster_member_lists`)

	// A session that dies under the holder: the next lead fails, and lets go.
	a.lead(ctx)
	var pid int
	if err := a.lock.QueryRowContext(ctx, `SELECT pg_backend_pid()`).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	exec(`SELECT pg_terminate_backend(` + strconv.Itoa(pid) + `)`)
	a.lead(ctx)
	if a.holding.Load() {
		t.Error("held the lock of a dead session")
	}

	// A list is never published empty: with no live instance, nothing.
	exec(`DELETE FROM cluster_member_lists`)
	exec(`UPDATE cluster_instances SET last_seen = now() - interval '1 hour'`)
	a.lead(ctx)
	if lists() != 0 || !a.holding.Load() {
		t.Errorf("an empty list: %d lists, holding %v", lists(), a.holding.Load())
	}
	a.dropLock(nil)
}

// The tables are made once, by whichever start comes first, and a start
// that cannot make them fails.
func TestMembersTablesFailures(t *testing.T) {
	dsn := freshPostgres(t)
	pool := membersPool(t, dsn)
	m := newClusterMetrics(nil)
	self := entity.ClusterMember{ID: "a"}
	pool.failBegin.Store(true)
	if _, err := newMembership(context.Background(), pool, self, fastMembers, m, func() {}, func() {}); err == nil {
		t.Error("no transaction, no error")
	}
	pool.failBegin.Store(false)
	// A version that cannot be read, or is before 14, stops the start.
	pool.failQuery.Store(true)
	if _, err := newMembership(context.Background(), pool, self, fastMembers, m, func() {}, func() {}); err == nil || !strings.Contains(err.Error(), "Postgres version") {
		t.Errorf("no version: %v", err)
	}
	pool.failQuery.Store(false)
	pool.oldServer.Store(true)
	if _, err := newMembership(context.Background(), pool, self, fastMembers, m, func() {}, func() {}); err == nil || !strings.Contains(err.Error(), "Postgres 14 or later") {
		t.Errorf("Postgres 13 started: %v", err)
	}
	pool.oldServer.Store(false)
	if err := membersServerSupported(130022); err == nil || !strings.Contains(err.Error(), "Postgres 14 or later") {
		t.Errorf("Postgres 13: %v", err)
	}
	if err := membersServerSupported(140000); err != nil {
		t.Errorf("Postgres 14: %v", err)
	}
	// Another start holds the lock past this one's deadline.
	other, err := pool.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.ExecContext(context.Background(), `SELECT pg_advisory_lock($1)`, migrationLockKey); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	_, err = newMembership(ctx, pool, self, fastMembers, m, func() {}, func() {})
	cancel()
	discard(other)
	if err == nil || !strings.Contains(err.Error(), "membership tables") {
		t.Errorf("the lock never taken: %v", err)
	}
	// Made twice, the second finds them.
	for range 2 {
		if _, err := newMembership(context.Background(), pool, self, fastMembers, m, func() {}, func() {}); err != nil {
			t.Fatal(err)
		}
	}
	// A list that cannot be read is logged, and judges nothing.
	ms, err := newMembership(context.Background(), pool, self, fastMembers, m, func() {}, func() {})
	if err != nil {
		t.Fatal(err)
	}
	pool.failQuery.Store(true)
	ms.tick(context.Background())
	if !ms.fenced.Load() {
		t.Error("unfenced on a failed read")
	}
}

// The lock's session carries the timeouts that end it once the holder goes
// quiet, mid-transaction included; a session that misses the lock goes back
// to the pool untouched; and one whose try fails is closed, as it may hold
// the lock.
func TestMembersLockSession(t *testing.T) {
	dsn := freshPostgres(t)
	ctx := context.Background()
	a := newMember(t, dsn, "a", fastMembers)
	if !a.acquire(ctx) {
		t.Fatal("no lock")
	}
	for _, name := range []string{"idle_session_timeout", "idle_in_transaction_session_timeout", "tcp_user_timeout"} {
		var got string
		if err := a.lock.QueryRowContext(ctx, `SELECT setting FROM pg_settings WHERE name = $1`, name).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != "150" {
			t.Errorf("%s = %s", name, got)
		}
	}

	// b misses the lock: its session is pooled again, with no timeout set.
	b := newMember(t, dsn, "b", fastMembers)
	b.pool.SetMaxOpenConns(1)
	var pid int
	if err := b.pool.QueryRow(`SELECT pg_backend_pid()`).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	if b.acquire(ctx) {
		t.Fatal("two holders")
	}
	var again int
	var idle string
	if err := b.pool.QueryRow(`SELECT pg_backend_pid(), current_setting('idle_session_timeout')`).Scan(&again, &idle); err != nil {
		t.Fatal(err)
	}
	if again != pid || idle != "0" {
		t.Errorf("the missed try's session: pid %d then %d, idle_session_timeout %s", pid, again, idle)
	}
	a.dropLock(nil)

	// A role that may not set the timeouts takes the lock, then fails: the
	// session is closed, and the lock with it.
	role := fmt.Sprintf("members_%d", time.Now().UnixNano())
	admin := a.pool.DB
	for _, q := range []string{
		`CREATE ROLE ` + role + ` LOGIN PASSWORD 'p'`,
		`REVOKE EXECUTE ON FUNCTION pg_catalog.set_config(text, text, boolean) FROM PUBLIC`,
	} {
		if _, err := admin.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { _, _ = admin.Exec(`DROP ROLE IF EXISTS ` + role) })
	limited := &membership{db: membersPool(t, dsn+" user="+role+" password=p"), t: fastMembers, metrics: newClusterMetrics(nil)}
	if limited.acquire(ctx) || limited.holding.Load() {
		t.Error("held without its timeouts")
	}
	waitMembers(t, time.Second, "the lock let go", func() bool { n, _ := lockHolders(t, admin); return n == 0 })
}

// drain waits for the fence, but never past its context.
func TestMembersDrainStopsAtItsContext(t *testing.T) {
	a := newMember(t, freshPostgres(t), "a", fastMembers)
	a.fenced.Store(false)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	started := time.Now()
	a.drain(ctx)
	if took := time.Since(started); took > time.Second || !a.draining.Load() {
		t.Errorf("drained in %s, draining %v", took, a.draining.Load())
	}
}

// A start under the id of a live instance at other addresses is refused;
// the same addresses are that instance restarting, and a stale row is an
// instance gone.
func TestMembersRefuseALiveInstanceWithTheSameID(t *testing.T) {
	dsn := freshPostgres(t)
	live := startMember(t, dsn, "x1", fastMembers)
	waitMembers(t, 5*time.Second, "x1 beats", live.started.Load)
	join := func(self entity.ClusterMember) error {
		ms, err := newMembership(context.Background(), membersPool(t, dsn), self, fastMembers, newClusterMetrics(nil), func() {}, func() {})
		if ms != nil {
			ms.watchdog.Stop()
		}
		return err
	}

	err := join(entity.ClusterMember{ID: "x1", UpstreamAddr: "10.0.0.6:8080", InternalAddr: "x1:9090"})
	if err == nil || !strings.Contains(err.Error(), `cluster: another live instance uses the instance id "x1": give every instance its own idgen.node`) || !strings.Contains(err.Error(), "MONOFLAKE_NODE") {
		t.Errorf("another upstream address: %v", err)
	}
	if err := join(entity.ClusterMember{ID: "x1", UpstreamAddr: "x1:8080", InternalAddr: "10.0.0.6:9090"}); err == nil {
		t.Error("another internal address was let in")
	}
	if err := join(entity.ClusterMember{ID: "x1", UpstreamAddr: "x1:8080", InternalAddr: "x1:9090"}); err != nil {
		t.Errorf("the same addresses, a restart: %v", err)
	}
	if err := join(entity.ClusterMember{ID: "x2", UpstreamAddr: "10.0.0.6:8080", InternalAddr: "10.0.0.6:9090"}); err != nil {
		t.Errorf("another id: %v", err)
	}

	live.halt()
	if _, err := live.pool.Exec(`UPDATE cluster_instances SET last_seen = now() - interval '1 hour' WHERE instance_id = 'x1'`); err != nil {
		t.Fatal(err)
	}
	if err := join(entity.ClusterMember{ID: "x1", UpstreamAddr: "10.0.0.6:8080", InternalAddr: "10.0.0.6:9090"}); err != nil {
		t.Errorf("a stale row: %v", err)
	}
}

// Instances starting together under one id: the first beat is one atomic
// statement, so exactly one starts, however they interleave.
func TestMembersOneOfTwinsStartingTogetherStarts(t *testing.T) {
	dsn := freshPostgres(t)
	pool := membersPool(t, dsn)
	if err := createMembersTables(context.Background(), pool); err != nil {
		t.Fatal(err)
	}
	const twins = 8
	var (
		wg      sync.WaitGroup
		started atomic.Int32
		gate    = make(chan struct{})
	)
	for i := range twins {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-gate
			self := entity.ClusterMember{ID: "x1", UpstreamAddr: fmt.Sprintf("10.0.0.%d:8080", i+1), InternalAddr: fmt.Sprintf("10.0.0.%d:9090", i+1)}
			ms, err := newMembership(context.Background(), pool, self, fastMembers, newClusterMetrics(nil), func() {}, func() {})
			switch {
			case err == nil:
				ms.watchdog.Stop()
				started.Add(1)
			case !strings.Contains(err.Error(), "another live instance uses the instance id"):
				t.Errorf("twin %d: %v", i, err)
			}
		}()
	}
	close(gate)
	wg.Wait()
	if n := started.Load(); n != 1 {
		t.Errorf("%d of %d twins started", n, twins)
	}
}

// A first beat that fails stops the start, naming it.
func TestMembersAFailedFirstBeatStopsTheStart(t *testing.T) {
	db := membersPool(t, freshPostgres(t))
	db.failExec.Store(true)
	_, err := newMembership(context.Background(), db, entity.ClusterMember{ID: "x1", UpstreamAddr: "x1:8080", InternalAddr: "x1:9090"}, fastMembers, newClusterMetrics(nil), func() {}, func() {})
	if err == nil || !strings.HasPrefix(err.Error(), "cluster: the first heartbeat: ") {
		t.Errorf("err = %v", err)
	}
}

// An instance whose row went stale and was taken by another live instance
// beats no more over it and fences, and the other is never displaced: the
// two cannot flap.
func TestMembersATakenIDFencesAndNeverFlaps(t *testing.T) {
	dsn := freshPostgres(t)
	a := startMember(t, dsn, "x1", fastMembers)
	waitMembers(t, 5*time.Second, "x1 serves", func() bool { return !a.fenced.Load() })

	// a's beats stop past the live window; b starts under its id elsewhere.
	a.pool.failExec.Store(true)
	waitMembers(t, 5*time.Second, "a fences", a.fenced.Load)
	time.Sleep(fastMembers.Live)
	b, err := newMembership(context.Background(), membersPool(t, dsn), entity.ClusterMember{ID: "x1", UpstreamAddr: "10.0.0.6:8080", InternalAddr: "10.0.0.6:9090"}, fastMembers, newClusterMetrics(nil), func() {}, func() {})
	if err != nil {
		t.Fatal(err)
	}
	b.start()
	t.Cleanup(b.stop)

	// a's beats come back: they change nothing, and a stays fenced.
	a.pool.failExec.Store(false)
	if err := a.beat(context.Background()); !errors.Is(err, errInstanceIDTaken) {
		t.Fatalf("a's beat: %v", err)
	}
	time.Sleep(6 * fastMembers.Tick)
	if !a.fenced.Load() {
		t.Error("a unfenced under a taken id")
	}
	var upstream string
	if err := a.pool.QueryRow(`SELECT upstream_addr FROM cluster_instances WHERE instance_id = 'x1'`).Scan(&upstream); err != nil || upstream != "10.0.0.6:8080" {
		t.Errorf("the row is %q, %v: b was displaced", upstream, err)
	}
}
