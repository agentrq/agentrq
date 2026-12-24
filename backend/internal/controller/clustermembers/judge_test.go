// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clustermembers

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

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
	if f, _ := count(); f != 1 || metrics.fenceCount(FenceNotListed) != 1 {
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
	ms.judge(entity.ClusterMembers{Now: dbNow, Current: cur, Next: next(2, 300*time.Millisecond)}, 100*time.Millisecond)
	if !ms.fenced.Load() || armedNow() != 2 {
		t.Fatalf("fenced %v, armed %d", ms.fenced.Load(), armedNow())
	}
	waitMembers(t, time.Second, "the switch", func() bool { return !ms.fenced.Load() })
	if took := time.Since(armed); took < 300*time.Millisecond {
		t.Errorf("unfenced %s after the read, before the switch", took)
	}

	// Armed again, the watchdog fences and disarms it: it never unfences.
	ms.fence(FenceHeartbeat)
	ms.judge(entity.ClusterMembers{Now: dbNow, Current: cur, Next: next(3, 100*time.Millisecond)}, 0)
	ms.fence(FenceHeartbeat)
	time.Sleep(200 * time.Millisecond)
	if !ms.fenced.Load() || armedNow() != 0 {
		t.Errorf("unfenced while the beats fail: fenced %v, armed %d", ms.fenced.Load(), armedNow())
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
func (s stubRepository) Beat(context.Context, model.ClusterInstanceRow, bool, time.Duration) (bool, error) {
	return s.changed, s.beatErr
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
