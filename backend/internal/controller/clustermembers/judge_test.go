// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clustermembers

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/ownedaccounts"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	membersrepo "github.com/agentrq/agentrq/backend/internal/repository/clustermembers"
)

// judge times a fence by the database's clock: the distance from its now
// to the waiting list's time, less the read's own time, whatever the
// local clock says.
func TestJudgeUsesTheDatabaseClock(t *testing.T) {
	fences, unfences := 0, 0
	var mu sync.Mutex
	metrics := newFakeMetrics()
	ms := &membership{self: entity.ClusterMember{ID: "a"}, metrics: metrics, fencer: funcFencer{
		fence:   func() { mu.Lock(); fences++; mu.Unlock() },
		unfence: func() { mu.Lock(); unfences++; mu.Unlock() }}}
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

	ms.judge(entity.ClusterMembers{Now: dbNow, Current: list(1, dbNow, "a")}, stampOf(time.Now()))
	if f, u := count(); ms.fenced.Load() || f != 0 || u != 1 {
		t.Fatalf("listed: fenced %v, %d fences, %d unfences", ms.fenced.Load(), f, u)
	}

	// The next list leaves it out 300 ms ahead; the read took 100 ms.
	armed := time.Now()
	ms.judge(entity.ClusterMembers{Now: dbNow, Current: list(1, dbNow, "a"), Next: list(2, dbNow.Add(300*time.Millisecond), "b")}, stampOf(time.Now().Add(-100*time.Millisecond)))
	// The same list again keeps the timer.
	ms.judge(entity.ClusterMembers{Now: dbNow.Add(50 * time.Millisecond), Current: list(1, dbNow, "a"), Next: list(2, dbNow.Add(300*time.Millisecond), "b")}, stampOf(time.Now()))
	waitMembers(t, time.Second, "the switch", func() bool { return ms.fenced.Load() })
	if took := time.Since(armed); took < 190*time.Millisecond || took > 400*time.Millisecond {
		t.Errorf("fenced %s after the read, want 200 ms", took)
	}
	if f, _ := count(); f != 1 || metrics.fenceCount(FenceNotListed) != 1 {
		t.Errorf("%d fences", f)
	}

	// A list in force that names it unfences it; one waiting that names it
	// too disarms nothing armed.
	ms.judge(entity.ClusterMembers{Now: dbNow, Current: list(3, dbNow, "a"), Next: list(4, dbNow.Add(time.Hour), "a")}, stampOf(time.Now()))
	if ms.fenced.Load() || ms.armed != 0 {
		t.Fatalf("fenced %v, armed %d", ms.fenced.Load(), ms.armed)
	}

	// A timer disarmed by a later read never fences.
	ms.judge(entity.ClusterMembers{Now: dbNow, Current: list(3, dbNow, "a"), Next: list(5, dbNow.Add(100*time.Millisecond), "b")}, stampOf(time.Now()))
	ms.judge(entity.ClusterMembers{Now: dbNow, Current: list(3, dbNow, "a"), Next: list(6, dbNow.Add(time.Hour), "a", "b")}, stampOf(time.Now()))
	time.Sleep(200 * time.Millisecond)
	if ms.fenced.Load() {
		t.Error("a disarmed switch fenced")
	}
	// One that fires after another was armed does nothing either.
	ms.judge(entity.ClusterMembers{Now: dbNow, Current: list(3, dbNow, "a"), Next: list(7, dbNow.Add(time.Hour), "b")}, stampOf(time.Now()))
	stale := ms.switchAt
	ms.judge(entity.ClusterMembers{Now: dbNow, Current: list(3, dbNow, "a"), Next: list(8, dbNow.Add(time.Hour), "b")}, stampOf(time.Now()))
	stale.Reset(0)
	time.Sleep(50 * time.Millisecond)
	if ms.fenced.Load() || ms.armed != 8 {
		t.Errorf("a replaced timer fenced: %v, armed %d", ms.fenced.Load(), ms.armed)
	}

	// No list in force, or one without it, fences at once; a waiting list
	// that names it arms its unfence.
	ms.judge(entity.ClusterMembers{Now: dbNow, Next: list(9, dbNow.Add(time.Hour), "a")}, stampOf(time.Now()))
	if !ms.fenced.Load() || ms.armed != 9 {
		t.Errorf("no list in force: fenced %v, armed %d", ms.fenced.Load(), ms.armed)
	}
	ms.judge(entity.ClusterMembers{Now: dbNow, Current: list(9, dbNow, "b")}, stampOf(time.Now()))
	if f, _ := count(); f != 2 {
		t.Errorf("a fenced instance fenced again: %d", f)
	}
}

// A fenced instance that the waiting list names serves from that list's
// time, measured from the database's now, never before it, whatever the
// read took; the heartbeat watchdog disarms it.
func TestUnfenceAtTheSwitch(t *testing.T) {
	ms := &membership{self: entity.ClusterMember{ID: "a"}, metrics: newFakeMetrics(), fencer: noFencer}
	ms.fenced.Store(true)
	armedNow := func() int64 { ms.mu.Lock(); defer ms.mu.Unlock(); return ms.armed }
	dbNow := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	cur := &entity.ClusterMemberList{Epoch: 1, EffectiveAt: dbNow, Members: []entity.ClusterMember{{ID: "b"}}}
	next := func(epoch int64, in time.Duration) *entity.ClusterMemberList {
		return &entity.ClusterMemberList{Epoch: epoch, EffectiveAt: dbNow.Add(in), Members: []entity.ClusterMember{{ID: "a"}, {ID: "b"}}}
	}
	armed := time.Now()
	// The read took 100 ms: the unfence still waits the whole 300.
	ms.judge(entity.ClusterMembers{Now: dbNow, Current: cur, Next: next(2, 300*time.Millisecond)}, stampOf(time.Now().Add(-100*time.Millisecond)))
	if !ms.fenced.Load() || armedNow() != 2 {
		t.Fatalf("fenced %v, armed %d", ms.fenced.Load(), armedNow())
	}
	waitMembers(t, time.Second, "the switch", func() bool { return !ms.fenced.Load() })
	if took := time.Since(armed); took < 300*time.Millisecond {
		t.Errorf("unfenced %s after the read, before the switch", took)
	}

	// Armed again, the watchdog fences and disarms it: it never unfences.
	ms.lapse()
	ms.judge(entity.ClusterMembers{Now: dbNow, Current: cur, Next: next(3, 100*time.Millisecond)}, stampOf(time.Now()))
	ms.lapse()
	time.Sleep(200 * time.Millisecond)
	if !ms.fenced.Load() || armedNow() != 0 {
		t.Errorf("unfenced while the beats fail: fenced %v, armed %d", ms.fenced.Load(), armedNow())
	}
}

// A switch to serving that comes while a tick fences again waits for it:
// the fencer ends open, as the instance serves. Otherwise it would refuse
// every account until the next fence, though the list in force names it.
func TestASwitchDuringASweepServes(t *testing.T) {
	owned := ownedaccounts.New(nil)
	ms := &membership{repo: stubRepository{beatErr: errFlaky}, self: entity.ClusterMember{ID: "a"}, t: DefaultTimings, metrics: newFakeMetrics()}
	switched := make(chan struct{})
	ms.fencer = funcFencer{unfence: owned.Unfence, fence: func() {
		go func() {
			defer close(switched)
			ms.judge(entity.ClusterMembers{Current: &entity.ClusterMemberList{Epoch: 1, Members: []entity.ClusterMember{{ID: "a"}}}}, stampOf(time.Now()))
		}()
		// The switch is done, or waits for this fence.
		select {
		case <-switched:
		case <-time.After(100 * time.Millisecond):
		}
		owned.Fence()
	}}
	ms.fenced.Store(true)
	ms.tick(context.Background())
	<-switched
	owned.Record(42)
	if ms.fenced.Load() || !owned.Owns(42) {
		t.Errorf("fenced %v, owns the account %v", ms.fenced.Load(), owned.Owns(42))
	}
}

// A read that still shows a list waiting, judged after the switch to that
// list, does not undo it: an old owner would serve again, and a new one
// would drop what it had just taken.
func TestAReadFromBeforeTheSwitchKeepsIt(t *testing.T) {
	self, other := entity.ClusterMember{ID: "a"}, entity.ClusterMember{ID: "b"}
	dbNow := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	for name, c := range map[string]struct{ from, to entity.ClusterMember }{"leaving": {self, other}, "joining": {other, self}} {
		t.Run(name, func(t *testing.T) {
			var calls atomic.Int32
			count := func() { calls.Add(1) }
			ms := &membership{self: self, t: DefaultTimings, metrics: newFakeMetrics(), fencer: funcFencer{fence: count, unfence: count}}
			ms.fenced.Store(c.from != self)
			next := &entity.ClusterMemberList{Epoch: 2, EffectiveAt: dbNow.Add(50 * time.Millisecond), Members: []entity.ClusterMember{c.to}}
			before := entity.ClusterMembers{Now: dbNow, Current: &entity.ClusterMemberList{Epoch: 1, Members: []entity.ClusterMember{c.from}}, Next: next}
			fenced := c.to != self
			sent := time.Now()
			ms.judge(before, stampOf(time.Now()))
			waitMembers(t, 5*time.Second, "the switch", func() bool { return ms.fenced.Load() == fenced })
			// Sent before the switch, judged after it.
			ms.judge(before, stampOf(sent))
			if ms.fenced.Load() != fenced || calls.Load() != 1 {
				t.Errorf("fenced %v after the read, want %v; %d switches", ms.fenced.Load(), fenced, calls.Load())
			}
			// In force, the list is judged as ever, and so is the next one.
			ms.judge(entity.ClusterMembers{Now: dbNow, Current: next, Next: &entity.ClusterMemberList{Epoch: 3, EffectiveAt: dbNow, Members: []entity.ClusterMember{c.from}}}, stampOf(time.Now()))
			waitMembers(t, 5*time.Second, "the next switch", func() bool { return ms.fenced.Load() != fenced })
		})
	}
}

// A fence comes ahead of the list's time by its read's own time, and a slow
// read sent before that fence is judged after it: it does not undo it.
func TestASlowReadKeepsAnEarlyFence(t *testing.T) {
	self, other := entity.ClusterMember{ID: "a"}, entity.ClusterMember{ID: "b"}
	at := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	metrics := newFakeMetrics()
	ms := &membership{self: self, t: DefaultTimings, metrics: metrics, fencer: noFencer}
	v := entity.ClusterMembers{Now: at.Add(-900 * time.Millisecond), Current: &entity.ClusterMemberList{Epoch: 1, Members: []entity.ClusterMember{self}},
		Next: &entity.ClusterMemberList{Epoch: 2, EffectiveAt: at, Members: []entity.ClusterMember{other}}}
	ms.judge(v, stampOf(time.Now().Add(-900*time.Millisecond)))
	waitMembers(t, 5*time.Second, "the fence", ms.fenced.Load)
	v.Now = at.Add(-1800 * time.Millisecond)
	ms.judge(v, stampOf(time.Now().Add(-900*time.Millisecond)))
	// Nor does one sent after it, while the list is ahead by no more than
	// the fence came early.
	v.Now = at.Add(-500 * time.Millisecond)
	ms.judge(v, stampOf(time.Now()))
	if !ms.fenced.Load() || metrics.fenceCount(FenceNotListed) != 1 {
		t.Errorf("fenced %v, %d fences", ms.fenced.Load(), metrics.fenceCount(FenceNotListed))
	}
}

// A read sent after a switch that shows the list waiting again means the
// database's clock went back, as a jump or a failover makes it. It is
// judged: a new owner that went on serving would do so beside an old one,
// which the same clock lets serve again.
func TestAReadSentAfterTheSwitchIsJudged(t *testing.T) {
	self, other := entity.ClusterMember{ID: "a"}, entity.ClusterMember{ID: "b"}
	dbNow := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	for name, c := range map[string]struct{ from, to entity.ClusterMember }{"leaving": {self, other}, "joining": {other, self}} {
		t.Run(name, func(t *testing.T) {
			ms := &membership{self: self, t: DefaultTimings, metrics: newFakeMetrics(), fencer: noFencer}
			ms.fenced.Store(c.from != self)
			defer func() {
				ms.mu.Lock()
				defer ms.mu.Unlock()
				ms.disarmLocked()
			}()
			next := &entity.ClusterMemberList{Epoch: 2, EffectiveAt: dbNow.Add(50 * time.Millisecond), Members: []entity.ClusterMember{c.to}}
			v := entity.ClusterMembers{Now: dbNow, Current: &entity.ClusterMemberList{Epoch: 1, Members: []entity.ClusterMember{c.from}}, Next: next}
			fenced := c.to != self
			ms.judge(v, stampOf(time.Now()))
			waitMembers(t, 5*time.Second, "the switch", func() bool { return ms.fenced.Load() == fenced })
			v.Now = next.EffectiveAt.Add(-time.Second)
			ms.judge(v, stampOf(time.Now()))
			if ms.fenced.Load() == fenced {
				t.Errorf("fenced %v: the list in force says %v", ms.fenced.Load(), !fenced)
			}
		})
	}
}

// A read may wait for the lock behind a switch or the watchdog. The wait is
// part of its age: a fence timed without it would come that much late, after
// the new owner had started.
func TestAWaitForTheLockDoesNotDelayAFence(t *testing.T) {
	dbNow := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	ms := &membership{self: entity.ClusterMember{ID: "a"}, t: DefaultTimings, metrics: newFakeMetrics(), fencer: noFencer}
	defer func() {
		ms.mu.Lock()
		defer ms.mu.Unlock()
		ms.disarmLocked()
	}()
	v := entity.ClusterMembers{
		Now:     dbNow,
		Current: &entity.ClusterMemberList{Epoch: 1, Members: []entity.ClusterMember{{ID: "a"}}},
		Next:    &entity.ClusterMemberList{Epoch: 2, EffectiveAt: dbNow.Add(time.Second), Members: []entity.ClusterMember{{ID: "b"}}},
	}
	ms.mu.Lock()
	sent, done := time.Now(), make(chan struct{})
	go func() {
		ms.judge(v, stampOf(sent))
		close(done)
	}()
	time.Sleep(time.Second)
	ms.mu.Unlock()
	<-done
	// The list's time is past: not another second from here.
	waitMembers(t, 500*time.Millisecond, "the fence", ms.fenced.Load)
}

// A read set aside may have been right: the database's clock stepped back
// while it was on its way. The tick reads again at once, and only once: that
// read is judged, unless an early fence still holds it back. A beat goes
// beside it, so it does not make the next one late.
func TestATickReadsAgainAfterAListSetAside(t *testing.T) {
	dbNow := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	self, other := []model.ClusterStoredMember{{ID: "a"}}, []model.ClusterStoredMember{{ID: "b"}}
	for name, c := range map[string]struct {
		from, to []model.ClusterStoredMember
		// switches says the first read is overtaken by the switch.
		switches bool
		early    time.Duration
		reads    int
		fenced   bool
	}{
		"joining":                {other, self, true, 0, 2, true},
		"left, and fenced early": {self, other, true, time.Hour, 2, true},
		"nothing set aside":      {other, self, false, 0, 1, true},
	} {
		t.Run(name, func(t *testing.T) {
			next := &model.ClusterMemberListRow{Epoch: 2, EffectiveAt: dbNow.Add(time.Second), Members: c.to}
			repo := &viewRepo{view: model.ClusterMemberLists{Now: dbNow, Current: &model.ClusterMemberListRow{Epoch: 1, Members: c.from}, Next: next}}
			ms := &membership{repo: repo, self: entity.ClusterMember{ID: "a"}, t: DefaultTimings, metrics: newFakeMetrics(), fencer: noFencer, watchdog: time.NewTimer(time.Hour)}
			ms.fenced.Store(c.early == 0)
			defer func() {
				ms.mu.Lock()
				defer ms.mu.Unlock()
				ms.disarmLocked()
			}()
			repo.during = func(read int) {
				switch {
				case read == 2:
					waitMembers(t, 5*time.Second, "a beat beside the second read", func() bool { return repo.beats.Load() == 2 })
				case c.switches:
					ms.mu.Lock()
					defer ms.mu.Unlock()
					ms.switched, ms.switchedAt, ms.early = next.EffectiveAt, time.Now(), c.early
					if c.early == 0 {
						ms.unfenceLocked()
					} else {
						ms.fenceLocked(FenceNotListed)
					}
				}
			}
			ms.tick(context.Background())
			if repo.reads != c.reads {
				t.Errorf("%d reads, want %d", repo.reads, c.reads)
			}
			if beats := repo.beats.Load(); beats != int32(c.reads) {
				t.Errorf("%d beats for %d reads", beats, repo.reads)
			}
			if ms.fenced.Load() != c.fenced {
				t.Errorf("fenced %v, want %v", ms.fenced.Load(), c.fenced)
			}
		})
	}
}

// viewRepo answers every read of the lists with view, and calls during
// while each is on its way.
type viewRepo struct {
	membersrepo.Repository
	view   model.ClusterMemberLists
	during func(read int)
	reads  int
	beats  atomic.Int32
}

func (r *viewRepo) Beat(context.Context, model.ClusterInstanceRow, bool, time.Duration) (model.ClusterBeat, error) {
	r.beats.Add(1)
	return model.ClusterBeat{Changed: true}, nil
}

func (r *viewRepo) View(context.Context) (model.ClusterMemberLists, error) {
	r.reads++
	r.during(r.reads)
	return r.view, nil
}

// A failover may lose the list an instance switched to, and the next one
// published takes its epoch: that one is judged as any other. So is the
// same list once the database's clock says it is far off again.
func TestAnotherListWithTheSameEpochIsJudged(t *testing.T) {
	self, other := entity.ClusterMember{ID: "a"}, entity.ClusterMember{ID: "b"}
	dbNow := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	current := &entity.ClusterMemberList{Epoch: 1, Members: []entity.ClusterMember{self}}
	lost := &entity.ClusterMemberList{Epoch: 2, EffectiveAt: dbNow, Members: []entity.ClusterMember{other}}
	for name, v := range map[string]entity.ClusterMembers{
		"another list": {Now: dbNow, Current: current, Next: &entity.ClusterMemberList{Epoch: 2, EffectiveAt: dbNow.Add(500 * time.Millisecond), Members: []entity.ClusterMember{other}}},
		"clock back":   {Now: dbNow.Add(-time.Hour), Current: current, Next: lost},
	} {
		t.Run(name, func(t *testing.T) {
			ms := &membership{self: self, t: DefaultTimings, metrics: newFakeMetrics(), fencer: noFencer}
			ms.judge(entity.ClusterMembers{Now: dbNow, Current: current, Next: lost}, stampOf(time.Now()))
			waitMembers(t, 5*time.Second, "the switch", ms.fenced.Load)
			ms.judge(v, stampOf(time.Now()))
			ms.mu.Lock()
			defer ms.mu.Unlock()
			defer ms.disarmLocked()
			if ms.fenced.Load() || ms.armed != 2 {
				t.Errorf("fenced %v, armed %d: the list in force names it, the waiting one does not", ms.fenced.Load(), ms.armed)
			}
		})
	}
}

// A failover may lose a waiting list, and the next one published takes its
// epoch with a later time: the switch is armed for that time, not the lost
// one's, or a joining instance would serve before its list is in force.
func TestAReplacedWaitingListIsArmedAnew(t *testing.T) {
	self, other := entity.ClusterMember{ID: "a"}, entity.ClusterMember{ID: "b"}
	dbNow := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	view := func(at time.Duration) entity.ClusterMembers {
		return entity.ClusterMembers{Now: dbNow, Current: &entity.ClusterMemberList{Epoch: 1, Members: []entity.ClusterMember{other}},
			Next: &entity.ClusterMemberList{Epoch: 2, EffectiveAt: dbNow.Add(at), Members: []entity.ClusterMember{self}}}
	}
	ms := &membership{self: self, t: DefaultTimings, metrics: newFakeMetrics(), fencer: noFencer}
	ms.fenced.Store(true)
	ms.judge(view(50*time.Millisecond), stampOf(time.Now()))
	ms.judge(view(time.Hour), stampOf(time.Now()))
	time.Sleep(200 * time.Millisecond)
	ms.mu.Lock()
	defer ms.mu.Unlock()
	defer ms.disarmLocked()
	if !ms.fenced.Load() || !ms.armedAt.Equal(dbNow.Add(time.Hour)) {
		t.Errorf("fenced %v, armed for %s", ms.fenced.Load(), ms.armedAt)
	}
}

// Who sees an instance fenced, or serving, finds the fencer and the count
// already so.
func TestFencedIsSetLast(t *testing.T) {
	metrics := newFakeMetrics()
	var ms *membership
	var atFence, atUnfence, awayAtFence bool
	ms = &membership{metrics: metrics, fencer: funcFencer{
		fence:   func() { atFence, awayAtFence = ms.fenced.Load(), ms.Away() },
		unfence: func() { atUnfence = ms.fenced.Load() }}}
	ms.lapse()
	if atFence || !ms.fenced.Load() || metrics.fenceCount(FenceHeartbeat) != 1 {
		t.Errorf("fenced before its fencer was: %v, now %v", atFence, ms.fenced.Load())
	}
	// What is let go by the fence asks whether the database is away.
	if !awayAtFence || !ms.Away() {
		t.Errorf("away at the fence %v, after it %v", awayAtFence, ms.Away())
	}
	ms.lapsed = false
	ms.unfenceLocked()
	if ms.Away() {
		t.Error("serving, and still away")
	}
	if !atUnfence || ms.fenced.Load() {
		t.Errorf("serving before its fencer let it: %v, now fenced %v", !atUnfence, ms.fenced.Load())
	}
}

// Postgres before 14 is refused, naming its version.
func TestServerSupported(t *testing.T) {
	if err := serverSupported(130022); err == nil || err.Error() != "cluster: cluster mode needs Postgres 14 or later; this server is 130022" || !errors.Is(err, ErrServerTooOld) {
		t.Errorf("Postgres 13: %v", err)
	}
	if err := serverSupported(140000); err != nil {
		t.Errorf("Postgres 14: %v", err)
	}
}

// stubRepository answers New's calls from fields.
type stubRepository struct {
	membersrepo.Repository
	version             int
	versionErr, migrate error
	changed             bool
	beatErr             error
}

func (s stubRepository) ServerVersion(context.Context) (int, error) { return s.version, s.versionErr }
func (s stubRepository) Migrate(context.Context) error              { return s.migrate }
func (s stubRepository) Beat(context.Context, model.ClusterInstanceRow, bool, time.Duration) (model.ClusterBeat, error) {
	return model.ClusterBeat{Changed: s.changed}, s.beatErr
}

// Each step of a start that fails stops it, naming the step, in the text
// the app has always logged; zero timings are the defaults.
func TestNewFailures(t *testing.T) {
	self := entity.ClusterMember{ID: "x1", UpstreamAddr: "x1:8080", InternalAddr: "x1:9090"}
	start := func(r stubRepository) error {
		_, err := New(context.Background(), Params{Repository: r, Self: self, Metrics: newFakeMetrics(), Fencer: noFencer})
		return err
	}
	for name, c := range map[string]struct {
		r    stubRepository
		want string
		is   error
	}{
		"no version":  {stubRepository{versionErr: errFlaky}, "cluster: read the Postgres version: flaky: refused", ErrReadVersion},
		"Postgres 13": {stubRepository{version: 130022}, "cluster: cluster mode needs Postgres 14 or later; this server is 130022", ErrServerTooOld},
		"no tables":   {stubRepository{version: 140000, migrate: errFlaky}, "cluster: create the membership tables: flaky: refused", ErrCreateTables},
		"no beat":     {stubRepository{version: 140000, beatErr: errFlaky}, "cluster: the first heartbeat: flaky: refused", ErrFirstHeartbeat},
		"a taken id":  {stubRepository{version: 140000}, `cluster: another live instance uses the instance id "x1": give every instance its own idgen.node (AGENTRQ_NODE_ID), and its own cluster.instanceId (AGENTRQ_INSTANCE_ID) if one is set`, ErrIDInUse},
	} {
		if err := start(c.r); err == nil || err.Error() != c.want || !errors.Is(err, c.is) {
			t.Errorf("%s: %v", name, err)
		}
	}
	metrics := newFakeMetrics()
	fenced := false
	c, err := New(context.Background(), Params{Repository: stubRepository{version: 140000, changed: true}, Self: self, Metrics: metrics, Fencer: funcFencer{fence: func() { fenced = true }, unfence: func() {}}})
	if err != nil {
		t.Fatal(err)
	}
	ms := c.(*membership)
	ms.watchdog.Stop()
	if ms.t != DefaultTimings || !ms.fenced.Load() || !fenced || !metrics.fencedGauge() || !strings.Contains(ErrInstanceIDTaken.Error(), "this instance id") {
		t.Errorf("timings %+v, fenced %v, fencer %v, gauge %v", ms.t, ms.fenced.Load(), fenced, metrics.fencedGauge())
	}
}
