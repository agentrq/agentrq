// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clustermembers

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	membersrepo "github.com/agentrq/agentrq/backend/internal/repository/clustermembers"
)

// Exactly one instance holds the lock; when it dies, another takes over
// within two seconds, at the real tick.
func TestOneHolderAndTakeover(t *testing.T) {
	dsn := freshPostgres(t)
	timings := DefaultTimings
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
func TestListFollowsTheLiveSet(t *testing.T) {
	dsn := freshPostgres(t)
	a, b, c := startMember(t, dsn, "a", fastMembers), startMember(t, dsn, "b", fastMembers), startMember(t, dsn, "c", fastMembers)
	all := []*testMember{a, b, c}
	waitFor(t, "a, b and c in force", func() bool { got, ok := polledIDs(t, a); return ok && slices.Equal(got, []string{"a", "b", "c"}) })
	for _, m := range all {
		waitFor(t, m.self.ID+" serving", func() bool { return !m.fenced.Load() })
	}
	db := a.pool.DB
	before := readLists(t, db)

	// The one that stops beating is not the holder, which would take its
	// lists with it.
	quiet := c
	if c.holding.Load() {
		quiet, b = b, c
	}
	stoppedDB := databaseNow(t, db)
	quiet.halt()
	stopped := time.Now()
	var without storedList
	waitFor(t, quiet.self.ID+" out of a published list", func() bool {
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
	// Main's waits bounded these; the bounds stay, on the database's times.
	tookAtMost(t, quiet.self.ID+" out of a published list", stoppedDB, without.Published, 3*time.Second)
	t.Logf("left out of a published list %s after it stopped", time.Since(stopped))
	if got := ids(inForce(t, a)); !slices.Contains(got, quiet.self.ID) && time.Now().Before(without.EffectiveAt.Add(-50*time.Millisecond)) {
		t.Errorf("the list without it is in force early: %v", got)
	}
	waitFor(t, "the list without it in force", func() bool { got, ok := polledIDs(t, a); return ok && !slices.Contains(got, quiet.self.ID) })

	// A draining instance beats on, and leaves the list.
	drainedDB, drainedEpoch := databaseNow(t, db), lastEpoch(t, db)
	b.Drain(context.Background())
	var draining bool
	if err := db.QueryRow(`SELECT draining FROM cluster_instances WHERE instance_id = $1`, b.self.ID).Scan(&draining); err != nil || !draining {
		t.Fatalf("draining = %v, %v", draining, err)
	}
	waitFor(t, "only a in force", func() bool { got, ok := polledIDs(t, a); return ok && slices.Equal(got, []string{"a"}) })
	if err := db.QueryRow(`SELECT draining FROM cluster_instances WHERE instance_id = $1 AND last_seen > now() - interval '1 second'`, b.self.ID).Scan(&draining); err != nil || !draining {
		t.Errorf("a draining instance stopped beating: %v, %v", draining, err)
	}
	if l, ok := firstList(readLists(t, db), drainedEpoch, func(l storedList) bool { return !strings.Contains(l.Members, `"b"`) }); !ok {
		t.Error("no list left the draining instance out")
	} else {
		tookAtMost(t, "only a in force", drainedDB, l.EffectiveAt, 3*time.Second)
	}

	// A new instance joins.
	joinedDB, joinedEpoch := databaseNow(t, db), lastEpoch(t, db)
	d := startMember(t, dsn, "d", fastMembers)
	waitFor(t, "a and d in force", func() bool { got, ok := polledIDs(t, a); return ok && slices.Equal(got, []string{"a", "d"}) })
	waitFor(t, "d serving", func() bool { return !d.fenced.Load() })
	withD, ok := firstList(readLists(t, db), joinedEpoch, func(l storedList) bool { return strings.Contains(l.Members, `"d"`) })
	if !ok {
		t.Fatal("no list named the new instance")
	}
	tookAtMost(t, "a and d in force", joinedDB, withD.EffectiveAt, 3*time.Second)
	// d unfenced, by the database's clock, at the list's time or after,
	// within main's second.
	lo, hi := dbClock(t, db)
	unfenced := d.metrics.lastUnfence()
	if unfenced.Add(hi).Before(withD.EffectiveAt) {
		t.Errorf("d served %s before its list was in force", withD.EffectiveAt.Sub(unfenced.Add(hi)))
	}
	tookAtMost(t, "d serving", withD.EffectiveAt, unfenced.Add(lo), time.Second)

	// Every list read before is still there as it was, the numbers follow
	// one another, and each took effect Lead after its publication.
	// A lock that changed hands, as a publish past its tick under load
	// makes it, has its new holder clean up at once: the lists before the
	// one in force go, never that one or a later one.
	after := readLists(t, db)
	first := after[0].Epoch
	if cur := inForce(t, a); cur == nil || cur.Epoch < first {
		t.Fatalf("the cleanup took the list in force: in force %v, lists from %d", cur, first)
	}
	for _, l := range before {
		if l.Epoch >= first && after[l.Epoch-first] != l {
			t.Errorf("list %d changed: %+v, then %+v", l.Epoch, l, after[l.Epoch-first])
		}
	}
	for i, l := range after {
		if l.Epoch != first+int64(i) || l.EffectiveAt.Sub(l.Published) != fastMembers.Lead {
			t.Errorf("list %d: %+v", i, l)
		}
		if i > 0 && !l.Published.After(after[i-1].EffectiveAt) && !l.Published.Equal(after[i-1].EffectiveAt) {
			t.Errorf("list %d published while %d waited", l.Epoch, after[i-1].Epoch)
		}
	}
	// Every list stored was published once, and counted once by its
	// publisher if its commit was answered. One whose answer came too late,
	// as a slow disk makes it, is in force all the same, and not counted.
	// Stopped, the four publish no more, so the counts are final.
	answered, unanswered := map[int64]int{}, map[int64]bool{}
	for _, m := range append(all, d) {
		m.halt()
		if got := m.metrics.published(); got != len(m.log.answered) {
			t.Errorf("%s counted %d lists, published %v", m.self.ID, got, m.log.answered)
		}
		for _, epoch := range m.log.answered {
			answered[epoch]++
		}
		for _, epoch := range m.log.unanswered {
			unanswered[epoch] = true
		}
	}
	for epoch := range lastEpoch(t, db) {
		if n := answered[epoch+1]; n > 1 || n == 0 && !unanswered[epoch+1] {
			t.Errorf("list %d was published %d times", epoch+1, n)
		}
	}
	if ok, _ := a.metrics.heartbeats(); ok < 10 {
		t.Errorf("a's beats counted %v", ok)
	}
}

// A commit that lands while its answer is lost: the holder lets go of the
// lock, and the list stays the one list. The next lead, its or another's,
// finds it waiting or in force, and publishes no second one.
func TestAListWhoseAnswerIsLost(t *testing.T) {
	timings := handMembers()
	// Long enough that the list still waits when it is looked at.
	timings.Lead = time.Hour
	a := newMember(t, freshPostgres(t), "a", timings)
	ctx := context.Background()
	a.log.loseAnswer.Store(true)
	a.lead(ctx)
	if a.holding.Load() || a.metrics.published() != 0 {
		t.Fatalf("holding %v, %d counted after a lost answer", a.holding.Load(), a.metrics.published())
	}
	a.log.loseAnswer.Store(false)
	stored := readLists(t, a.pool.DB)
	if len(stored) != 1 || stored[0].Epoch != 1 {
		t.Fatalf("stored %+v", stored)
	}
	if v, err := a.Members(ctx); err != nil || v.Next == nil || !v.Next.Has(a.self) {
		t.Errorf("the list is not the one waiting: %+v, %v", v, err)
	}
	// The server frees a dropped session's lock a moment after the drop.
	waitFor(t, "the lock free", func() bool { n, _ := lockHolders(t, a.pool.DB); return n == 0 })
	a.lead(ctx)
	if !a.holding.Load() {
		t.Fatal("the lock was not taken again")
	}
	if _, err := a.pool.Exec(`UPDATE cluster_member_lists SET effective_at = now()`); err != nil {
		t.Fatal(err)
	}
	a.lead(ctx)
	if !a.holding.Load() || len(readLists(t, a.pool.DB)) != 1 || a.metrics.published() != 0 {
		t.Errorf("holding %v, lists %+v, %d counted", a.holding.Load(), readLists(t, a.pool.DB), a.metrics.published())
	}
	a.dropLock(nil)
}

// An instance the list in force leaves out fences at the list's time:
// its owned set empties and stays empty, and it serves again once listed.
func TestFenceAtTheSwitch(t *testing.T) {
	dsn := freshPostgres(t)
	a, b := startMember(t, dsn, "a", fastMembers), startMember(t, dsn, "b", fastMembers)
	waitFor(t, "a and b in force", func() bool { got, ok := polledIDs(t, a); return ok && slices.Equal(got, []string{"a", "b"}) })
	waitFor(t, "b serving", func() bool { return !b.fenced.Load() })
	b.owned.Record(42)
	if !b.owned.Owns(42) {
		t.Fatal("b did not record an account")
	}
	if got := b.metrics.fenceCount(FenceNotListed); got != 0 {
		t.Fatalf("fences before = %v", got)
	}

	drainedDB := databaseNow(t, a.pool.DB)
	b.Drain(context.Background())
	var next storedList
	waitFor(t, "a list without b", func() bool {
		lists := readLists(t, a.pool.DB)
		next = lists[len(lists)-1]
		return strings.Contains(next.Members, `"a"`) && !strings.Contains(next.Members, `"b"`)
	})
	waitFor(t, "b fenced", func() bool { return b.fenced.Load() })
	// When the fence ran, by the database's clock: the local moment it was
	// counted, moved by the clocks' offset, which one read brackets. How
	// late this poll saw it does not count.
	fencedAt := b.metrics.lastFence()
	sent := time.Now()
	var dbNow time.Time
	if err := a.pool.QueryRow(`SELECT now()`).Scan(&dbNow); err != nil {
		t.Fatal(err)
	}
	took := time.Since(sent)
	// The offset lies in [dbNow-received, dbNow-sent]; early is a range.
	earliest := next.EffectiveAt.Sub(fencedAt.Add(dbNow.Sub(sent)))
	latest := earliest + took
	// Fenced at the switch or a read's time before it, never after: the
	// list is in force no later than a tick after the fence.
	if latest < -2*fastMembers.Tick || earliest > 2*fastMembers.Tick {
		t.Errorf("fenced between %s and %s before the switch", earliest, latest)
	}
	tookAtMost(t, "a list without b", drainedDB, next.Published, 3*time.Second)
	if b.owned.Owns(42) || b.owned.Len() != 0 {
		t.Error("a fenced instance still owns its account")
	}
	b.owned.Record(7)
	if b.owned.Len() != 0 {
		t.Error("a fenced instance recorded an account")
	}
	if got := b.metrics.fenceCount(FenceNotListed); got != 1 {
		t.Errorf("fences{not_listed} = %v", got)
	}
	if !b.metrics.fencedGauge() {
		t.Error("fenced gauge not set")
	}

	// Back from draining, b is listed again, and serves once that list is
	// in force.
	backDB := databaseNow(t, a.pool.DB)
	b.draining.Store(false)
	waitFor(t, "b serving again", func() bool { return !b.fenced.Load() })
	lo, _ := dbClock(t, a.pool.DB)
	tookAtMost(t, "b serving again", backDB, b.metrics.lastUnfence().Add(lo), 3*time.Second)
	if !slices.Contains(ids(inForce(t, a)), "b") {
		t.Error("b serves outside the list in force")
	}
	b.owned.Record(7)
	if !b.owned.Owns(7) || b.metrics.fencedGauge() {
		t.Error("b does not record again")
	}
}

// A database restart empties the beats, and a list published before an
// instance beats again leaves it out. Its reads failing, it closes all the
// same by that list's time.
func TestAListItCannotReadFencesInTime(t *testing.T) {
	dsn := freshPostgres(t)
	a := startMember(t, dsn, "a", fastMembers)
	b := startMember(t, dsn, "b", fastMembers)
	waitFor(t, "both serve", func() bool { return !a.fenced.Load() && !b.fenced.Load() })
	b.pool.failQuery.Store(true)
	var effective time.Time
	tx, err := a.pool.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM cluster_instances WHERE instance_id = 'b'`); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(`INSERT INTO cluster_member_lists (epoch, members, effective_at, published_at)
SELECT max(epoch) + 1, '[{"id": "a", "upstreamAddr": "a:8080", "internalAddr": "a:9090"}]', now() + interval '600 milliseconds', now() FROM cluster_member_lists
RETURNING effective_at`).Scan(&effective); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	waitMembers(t, 10*time.Second, "b closes", func() bool { return !b.metrics.lastFence().IsZero() })
	lo, _ := dbClock(t, a.pool.DB)
	// The simulated tests hold it to the moment; a busy machine runs late.
	if late := b.metrics.lastFence().Add(lo).Sub(effective); late > 100*time.Millisecond {
		t.Errorf("closed %s after the list without it was in force", late)
	}
	// Another list names it, and it serves again once it can read that.
	b.pool.failQuery.Store(false)
	waitFor(t, "b serves again", func() bool { return !b.fenced.Load() })
}

// An instance whose beats fail for FenceAfter fences, though the list in
// force still names it, and serves again once its beats land.
func TestFenceWhenBeatsFail(t *testing.T) {
	dsn := freshPostgres(t)
	timings := fastMembers
	timings.FenceAfter = DefaultTimings.FenceAfter
	a := startMember(t, dsn, "a", timings)
	b := startMember(t, dsn, "b", timings)
	waitMembers(t, 3*time.Second, "a and b serving", func() bool { return !a.fenced.Load() && !b.fenced.Load() })
	quiet := b
	if b.holding.Load() {
		quiet = a
	}
	quiet.owned.Record(42)
	quiet.pool.failBeats.Store(true)
	failing := time.Now()
	time.Sleep(timings.FenceAfter - 500*time.Millisecond)
	if quiet.fenced.Load() {
		t.Fatalf("fenced %s after the beats began to fail", time.Since(failing))
	}
	waitMembers(t, time.Second, "fenced on failing beats", func() bool { return quiet.fenced.Load() })
	t.Logf("fenced %s after the beats began to fail", time.Since(failing))
	if quiet.owned.Len() != 0 || quiet.metrics.fenceCount(FenceHeartbeat) != 1 {
		t.Errorf("owned %d, fences{heartbeat} %v", quiet.owned.Len(), quiet.metrics.fenceCount(FenceHeartbeat))
	}
	if _, failed := quiet.metrics.heartbeats(); failed < 3 {
		t.Errorf("failed beats counted %v", failed)
	}
	quiet.pool.failBeats.Store(false)
	waitMembers(t, 3*time.Second, "serving again", func() bool { return !quiet.fenced.Load() })
}

// The cleanup deletes the beats older than Stale and the lists before the
// one in force, and nothing else.
func TestCleanupDeletesOnlyStaleRows(t *testing.T) {
	dsn := freshPostgres(t)
	timings := handMembers()
	timings.Stale = 30 * time.Minute
	a := newMember(t, dsn, "a", timings)
	db := a.pool.DB
	if _, err := db.Exec(`INSERT INTO cluster_instances (instance_id, upstream_addr, internal_addr, started_at, last_seen) VALUES
('stale', 's:1', 's:2', now() - interval '1 hour', now() - interval '1 hour'),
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

// Members reads the database's clock, the newest list in force and the
// earliest waiting one.
func TestMembersAnswersCurrentAndNext(t *testing.T) {
	dsn := freshPostgres(t)
	a := newMember(t, dsn, "a", handMembers())
	ctx := context.Background()
	v, err := a.Members(ctx)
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
	if v, err = a.Members(ctx); err != nil {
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
	if _, err := a.Members(ctx); err == nil || !strings.Contains(err.Error(), "list 3") {
		t.Errorf("a broken next: %v", err)
	}
	if _, err := a.pool.Exec(`UPDATE cluster_member_lists SET members = '{"id": "a"}' WHERE epoch = 2`); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Members(ctx); err == nil || !strings.Contains(err.Error(), "list 2") {
		t.Errorf("a broken current: %v", err)
	}
	a.pool.failQuery.Store(true)
	if _, err := a.Members(ctx); err == nil {
		t.Error("a failed read answered")
	}
}

// Each failure on the way to a list, or to the lock, lets go of the lock
// and publishes nothing.
func TestFailuresDropTheLock(t *testing.T) {
	dsn := freshPostgres(t)
	a := newMember(t, dsn, "a", handMembers())
	ctx := context.Background()
	db := a.pool.DB
	exec := func(q string) {
		t.Helper()
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	lists := func() int { return len(readLists(t, db)) }
	// lead is a.lead once a dropped session's lock is free: the server lets
	// go of it a moment after the drop, and a try before then takes nothing.
	lead := func() {
		t.Helper()
		if !a.holding.Load() {
			waitFor(t, "the lock free", func() bool { n, _ := lockHolders(t, db); return n == 0 })
		}
		a.lead(ctx)
	}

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
	discardConn(other)

	// failing runs one lead with the database broken by q, undone by undo:
	// it must let go of the lock and publish nothing.
	failing := func(name, q, undo string) {
		t.Helper()
		if err := a.beat(ctx); err != nil {
			t.Fatal(err)
		}
		was := lists()
		exec(q)
		lead()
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
	lead()
	if !a.holding.Load() || lists() != 1 {
		t.Fatalf("no first list: holding %v, %d lists", a.holding.Load(), lists())
	}
	exec(`UPDATE cluster_member_lists SET effective_at = now() - interval '1 second'`)
	a.dropLock(nil)
	failing("the newest list broken", `UPDATE cluster_member_lists SET members = '{}'`, `UPDATE cluster_member_lists SET members = '[]'`)

	// The cleanup's deletes, each refused.
	cleanup := func(name, q, undo string) {
		t.Helper()
		lead()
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
	lead()
	_, pids := lockHolders(t, db)
	if len(pids) != 1 {
		t.Fatalf("%d sessions hold the lock", len(pids))
	}
	// With a timeout it answers once the session is gone, not once signalled.
	exec(`SELECT pg_terminate_backend(` + strconv.Itoa(pids[0]) + `, 10000)`)
	a.lead(ctx)
	if a.holding.Load() {
		t.Error("held the lock of a dead session")
	}

	// A list is never published empty: with no live instance, nothing.
	exec(`DELETE FROM cluster_member_lists`)
	exec(`UPDATE cluster_instances SET last_seen = now() - interval '1 hour'`)
	lead()
	if lists() != 0 || !a.holding.Load() {
		t.Errorf("an empty list: %d lists, holding %v", lists(), a.holding.Load())
	}
	a.dropLock(nil)
}

// The tables are made once, by whichever start comes first, and a start
// that cannot make them fails.
func TestTablesFailures(t *testing.T) {
	dsn := freshPostgres(t)
	pool := membersPool(t, dsn)
	m := newFakeMetrics()
	self := entity.ClusterMember{ID: "a"}
	pool.failBegin.Store(true)
	if _, err := join(context.Background(), pool, self, fastMembers, m); err == nil {
		t.Error("no transaction, no error")
	}
	pool.failBegin.Store(false)
	// A version that cannot be read, or is before 14, stops the start.
	pool.failQuery.Store(true)
	if _, err := join(context.Background(), pool, self, fastMembers, m); err == nil || !strings.Contains(err.Error(), "Postgres version") {
		t.Errorf("no version: %v", err)
	}
	pool.failQuery.Store(false)
	pool.oldServer.Store(true)
	if _, err := join(context.Background(), pool, self, fastMembers, m); err == nil || !strings.Contains(err.Error(), "Postgres 14 or later") {
		t.Errorf("Postgres 13 started: %v", err)
	}
	pool.oldServer.Store(false)
	// Another start holds the lock past this one's deadline.
	other, err := pool.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.ExecContext(context.Background(), `SELECT pg_advisory_lock(27416758083416689)`); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	_, err = join(ctx, pool, self, fastMembers, m)
	cancel()
	discardConn(other)
	if err == nil || !strings.Contains(err.Error(), "membership tables") {
		t.Errorf("the lock never taken: %v", err)
	}
	// Made twice, the second finds them.
	for range 2 {
		ms, err := join(context.Background(), pool, self, fastMembers, m)
		if err != nil {
			t.Fatal(err)
		}
		ms.watchdog.Stop()
	}
	// A list that cannot be read is logged, and judges nothing.
	ms, err := join(context.Background(), pool, self, fastMembers, m)
	if err != nil {
		t.Fatal(err)
	}
	pool.failQuery.Store(true)
	ms.tick(context.Background())
	if !ms.fenced.Load() {
		t.Error("unfenced on a failed read")
	}
}

// Drain waits for the fence, but never past its context.
func TestDrainStopsAtItsContext(t *testing.T) {
	a := newMember(t, freshPostgres(t), "a", fastMembers)
	a.fenced.Store(false)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	started := time.Now()
	a.Drain(ctx)
	if took := time.Since(started); took > time.Second || !a.draining.Load() {
		t.Errorf("drained in %s, draining %v", took, a.draining.Load())
	}
}

// A start under the id of a live instance at other addresses is refused;
// the same addresses are that instance restarting, and a stale row is an
// instance gone.
func TestRefuseALiveInstanceWithTheSameID(t *testing.T) {
	dsn := freshPostgres(t)
	// x1 counts as live however long a busy machine keeps its loop from beating.
	patient := fastMembers
	patient.Live = time.Minute
	live := startMember(t, dsn, "x1", patient)
	waitMembers(t, 5*time.Second, "x1 beats", live.started.Load)
	start := func(self entity.ClusterMember) error {
		ms, err := join(context.Background(), membersPool(t, dsn), self, patient, newFakeMetrics())
		if ms != nil {
			ms.watchdog.Stop()
		}
		return err
	}

	err := start(entity.ClusterMember{ID: "x1", UpstreamAddr: "10.0.0.6:8080", InternalAddr: "x1:9090"})
	if err == nil || !strings.Contains(err.Error(), `cluster: another live instance uses the instance id "x1": give every instance its own idgen.node`) || !strings.Contains(err.Error(), "AGENTRQ_NODE_ID") {
		t.Errorf("another upstream address: %v", err)
	}
	if err := start(entity.ClusterMember{ID: "x1", UpstreamAddr: "x1:8080", InternalAddr: "10.0.0.6:9090"}); err == nil {
		t.Error("another internal address was let in")
	}
	if err := start(entity.ClusterMember{ID: "x1", UpstreamAddr: "x1:8080", InternalAddr: "x1:9090"}); err != nil {
		t.Errorf("the same addresses, a restart: %v", err)
	}
	if err := start(entity.ClusterMember{ID: "x2", UpstreamAddr: "10.0.0.6:8080", InternalAddr: "10.0.0.6:9090"}); err != nil {
		t.Errorf("another id: %v", err)
	}

	live.halt()
	if _, err := live.pool.Exec(`UPDATE cluster_instances SET last_seen = now() - interval '1 hour' WHERE instance_id = 'x1'`); err != nil {
		t.Fatal(err)
	}
	if err := start(entity.ClusterMember{ID: "x1", UpstreamAddr: "10.0.0.6:8080", InternalAddr: "10.0.0.6:9090"}); err != nil {
		t.Errorf("a stale row: %v", err)
	}
}

// Instances starting together under one id: the first beat is one atomic
// statement, so exactly one starts, however they interleave.
func TestOneOfTwinsStartingTogetherStarts(t *testing.T) {
	dsn := freshPostgres(t)
	pool := membersPool(t, dsn)
	if err := membersrepo.New(pool).Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	const twins = 8
	// Live long, so no twin's row goes stale while the others start, as it
	// would under load in fastMembers' 400 ms, and then rightly be taken
	// over: only the claim itself decides.
	slow := fastMembers
	slow.Live = time.Minute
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
			ms, err := join(context.Background(), pool, self, slow, newFakeMetrics())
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
func TestAFailedFirstBeatStopsTheStart(t *testing.T) {
	db := membersPool(t, freshPostgres(t))
	db.failBeats.Store(true)
	_, err := join(context.Background(), db, entity.ClusterMember{ID: "x1", UpstreamAddr: "x1:8080", InternalAddr: "x1:9090"}, fastMembers, newFakeMetrics())
	if err == nil || !strings.HasPrefix(err.Error(), "cluster: the first heartbeat: ") {
		t.Errorf("err = %v", err)
	}
}

// An instance whose row went stale and was taken by another live instance
// beats no more over it and fences, and the other is never displaced: the
// two cannot flap.
func TestATakenIDFencesAndNeverFlaps(t *testing.T) {
	dsn := freshPostgres(t)
	a := startMember(t, dsn, "x1", fastMembers)
	waitMembers(t, 5*time.Second, "x1 serves", func() bool { return !a.fenced.Load() })

	// a's beats stop past the live window; b starts under its id elsewhere.
	a.pool.failBeats.Store(true)
	waitMembers(t, 5*time.Second, "a fences", a.fenced.Load)
	time.Sleep(fastMembers.Live)
	b, err := join(context.Background(), membersPool(t, dsn), entity.ClusterMember{ID: "x1", UpstreamAddr: "10.0.0.6:8080", InternalAddr: "10.0.0.6:9090"}, fastMembers, newFakeMetrics())
	if err != nil {
		t.Fatal(err)
	}
	b.Start()
	t.Cleanup(b.Stop)

	// a's beats come back: they change nothing, and a stays fenced.
	a.pool.failBeats.Store(false)
	if err := a.beat(context.Background()); !errors.Is(err, ErrInstanceIDTaken) {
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

// Instances lists the instances that beat within Live, draining ones too,
// with the database's clock.
func TestInstancesAnswersTheLiveBeats(t *testing.T) {
	dsn := freshPostgres(t)
	a := newMember(t, dsn, "a", handMembers())
	ctx := context.Background()
	if err := a.beat(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := a.pool.Exec(`INSERT INTO cluster_instances (instance_id, upstream_addr, internal_addr, started_at, last_seen, draining) VALUES
('b', 'b:8080', 'b:9090', now(), now(), true), ('old', 'old:8080', 'old:9090', now(), now() - interval '1 hour', false)`); err != nil {
		t.Fatal(err)
	}
	v, err := a.Instances(ctx)
	if err != nil || v.Now.IsZero() || len(v.Instances) != 2 {
		t.Fatalf("%+v, %v", v, err)
	}
	if got := v.Instances; got[0].ID != "a" || got[0].UpstreamAddr != "a:8080" || got[0].Draining || got[1].ID != "b" || !got[1].Draining {
		t.Errorf("%+v", got)
	}
	a.pool.failQuery.Store(true)
	if _, err := a.Instances(ctx); err == nil {
		t.Error("a failed read answered")
	}
}

// With nobody to take over, no list is published without a draining
// instance, so there is nothing to wait for.
func TestDrainDoesNotWaitWithNoOtherToTakeOver(t *testing.T) {
	dsn := freshPostgres(t)
	a := startMember(t, dsn, "a", fastMembers)
	waitFor(t, "a unfenced", func() bool { return !a.fenced.Load() })

	// Another that drains too takes nothing over.
	b := newMember(t, dsn, "b", fastMembers)
	b.draining.Store(true)
	if err := b.beat(context.Background()); err != nil {
		t.Fatal(err)
	}

	started := time.Now()
	a.Drain(context.Background())
	if took := time.Since(started); took >= fastMembers.Lead {
		t.Errorf("drained in %s", took)
	}
	if !a.draining.Load() || a.fenced.Load() {
		t.Errorf("draining %v, fenced %v", a.draining.Load(), a.fenced.Load())
	}
}

// Servers stopped together: the one that looked first saw the other still
// staying. It must look again, or it waits for a list nobody publishes.
func TestDrainStopsWaitingOnceTheOtherDrainsToo(t *testing.T) {
	dsn := freshPostgres(t)
	// Driven by hand, with no loops: no list is published, so only looking
	// again ends the wait. A long Lead makes a full wait plain.
	timings := handMembers()
	timings.Tick, timings.Lead, timings.FenceAfter = time.Second, time.Minute, time.Minute
	a, b := newMember(t, dsn, "a", timings), newMember(t, dsn, "b", timings)
	a.fenced.Store(false)

	done := make(chan struct{})
	go func() { a.Drain(context.Background()); close(done) }()
	select {
	case <-done:
		t.Fatal("did not wait for the other to take over")
	case <-time.After(2 * timings.Tick):
	}
	b.draining.Store(true)
	if err := b.beat(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * timings.Tick):
		t.Fatal("still waiting with the other draining too")
	}
}
