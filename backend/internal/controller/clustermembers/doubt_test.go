// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clustermembers

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	membersrepo "github.com/agentrq/agentrq/backend/internal/repository/clustermembers"
)

// clockRepo is a database whose beats and reads a test steers, in simulated
// time.
type clockRepo struct {
	membersrepo.Repository
	mu      sync.Mutex
	lists   model.ClusterMemberLists
	started time.Time
	// ahead is the database's clock against this one.
	ahead                time.Duration
	failBeats, failReads bool
	// slowRead is how long a read's answer takes.
	slowRead time.Duration
	// lateBeat is how long the next beat takes to reach the database.
	lateBeat time.Duration
	// during runs while a beat's answer, or a read's, is on its way.
	duringBeat, duringRead func()
}

func (r *clockRepo) ServerVersion(context.Context) (int, error) { return 140000, nil }
func (r *clockRepo) Migrate(context.Context) error              { return nil }
func (r *clockRepo) TryLock(context.Context, time.Duration) (membersrepo.Lock, error) {
	return nil, nil
}

// Instances answers another instance beside a, to take over from it.
func (r *clockRepo) Instances(context.Context, time.Duration) (model.ClusterInstancesSeen, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failReads {
		return model.ClusterInstancesSeen{}, errFlaky
	}
	return model.ClusterInstancesSeen{Instances: []model.ClusterInstanceSeen{{InstanceID: "b"}}}, nil
}

// set changes the database while the loops use it.
func (r *clockRepo) set(change func()) { r.mu.Lock(); defer r.mu.Unlock(); change() }

func (r *clockRepo) Beat(context.Context, model.ClusterInstanceRow, bool, time.Duration) (model.ClusterBeat, error) {
	r.mu.Lock()
	during, fail, late := r.duringBeat, r.failBeats, time.Duration(0)
	if !fail {
		r.duringBeat = nil
		late, r.lateBeat = r.lateBeat, 0
	}
	r.mu.Unlock()
	if fail {
		return model.ClusterBeat{}, errFlaky
	}
	time.Sleep(late)
	r.mu.Lock()
	b := model.ClusterBeat{Changed: true, StartedAt: r.started, SeenAt: time.Now().Add(r.ahead)}
	r.mu.Unlock()
	if during != nil {
		during()
	}
	return b, nil
}

func (r *clockRepo) View(ctx context.Context) (model.ClusterMemberLists, error) {
	r.mu.Lock()
	during, fail, slow, v := r.duringRead, r.failReads, r.slowRead, r.lists
	v.Now = time.Now().Add(r.ahead)
	if !fail {
		r.duringRead = nil
	}
	r.mu.Unlock()
	if fail {
		return model.ClusterMemberLists{}, errFlaky
	}
	if during != nil {
		during()
	}
	select {
	case <-ctx.Done():
		return model.ClusterMemberLists{}, ctx.Err()
	case <-time.After(slow):
		return v, nil
	}
}

// inSync runs f on a started member, listed and serving, in simulated time.
func inSync(t *testing.T, f func(ms *membership, r *clockRepo, metrics *fakeMetrics)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		self := entity.ClusterMember{ID: "a"}
		r := &clockRepo{started: time.Now(), lists: model.ClusterMemberLists{Current: &model.ClusterMemberListRow{Epoch: 1, Members: []model.ClusterStoredMember{{ID: "a"}}}}}
		metrics := newFakeMetrics()
		ms, err := newMembership(context.Background(), Params{Repository: r, Self: self, Metrics: metrics, Fencer: noFencer})
		if err != nil {
			t.Fatal(err)
		}
		ms.Start()
		defer ms.Stop()
		// Between two ticks, so that what f changes meets none half done.
		time.Sleep(3500 * time.Millisecond)
		synctest.Wait()
		if ms.fenced.Load() {
			t.Fatal("listed, and it does not serve")
		}
		f(ms, r, metrics)
	})
}

// servesFor is how long ms serves on from now, up to most.
func servesFor(ms *membership, most time.Duration) time.Duration {
	start := time.Now()
	for !ms.fenced.Load() && time.Since(start) < most {
		time.Sleep(10 * time.Millisecond)
		synctest.Wait()
	}
	return time.Since(start)
}

// Reads that fail alone never fence: beats that land keep the instance in
// every list.
func TestFailingReadsAloneNeverFence(t *testing.T) {
	inSync(t, func(ms *membership, r *clockRepo, _ *fakeMetrics) {
		r.set(func() { r.failReads = true })
		if got := servesFor(ms, time.Hour); got < time.Hour {
			t.Errorf("fenced after %s", got)
		}
	})
}

// When the row was gone or stale, a list may leave this instance out: with
// the reads failing it closes before that list could be in force. A read in
// time settles it.
func TestAMissedListFencesInTime(t *testing.T) {
	for name, c := range map[string]struct {
		lose func(r *clockRepo)
		// The last beat and read before it were half a second earlier.
		within time.Duration
	}{
		"its row gone":               {func(r *clockRepo) { r.set(func() { r.started = time.Now() }) }, 4500 * time.Millisecond},
		"the database's clock ahead": {func(r *clockRepo) { r.set(func() { r.ahead += 3 * time.Second }) }, 4500 * time.Millisecond},
		"its row stale by time": {func(r *clockRepo) {
			// One answered slowly, two failed, and one just before it lapses.
			r.set(func() { r.duringBeat = func() { time.Sleep(600 * time.Millisecond) } })
			time.Sleep(1200 * time.Millisecond)
			r.set(func() { r.failBeats = true })
			time.Sleep(2 * time.Second)
			r.set(func() { r.failBeats = false })
		}, 5300 * time.Millisecond},
		// As on a new connection: that alone is no jump of its clock.
		"stale, and the beat late to the database": {func(r *clockRepo) {
			r.set(func() { r.duringBeat = func() { time.Sleep(600 * time.Millisecond) } })
			time.Sleep(1200 * time.Millisecond)
			r.set(func() { r.failBeats = true })
			time.Sleep(2 * time.Second)
			r.set(func() { r.lateBeat, r.failBeats = 200*time.Millisecond, false })
		}, 5100 * time.Millisecond},
	} {
		t.Run(name, func(t *testing.T) {
			inSync(t, func(ms *membership, r *clockRepo, metrics *fakeMetrics) {
				r.set(func() { r.failReads = true })
				c.lose(r)
				if got := servesFor(ms, time.Minute); got > c.within || got < c.within-300*time.Millisecond {
					t.Errorf("fenced after %s, want just under %s", got, c.within)
				}
				if metrics.fenceCount(FenceUnread) != 1 {
					t.Errorf("fences %v", metrics.fences)
				}
				// Time alone never opens it: only a list read that names it.
				time.Sleep(time.Hour)
				synctest.Wait()
				if !ms.fenced.Load() {
					t.Error("opened again without a read")
				}
				r.set(func() { r.failReads = false })
				time.Sleep(1100 * time.Millisecond)
				if ms.fenced.Load() {
					t.Error("a list read names it, and it stays closed")
				}
			})
			inSync(t, func(ms *membership, r *clockRepo, _ *fakeMetrics) {
				r.set(func() { r.failReads = true })
				c.lose(r)
				time.Sleep(2 * time.Second)
				r.set(func() { r.failReads = false })
				time.Sleep(2 * time.Second)
				r.set(func() { r.failReads = true })
				if got := servesFor(ms, time.Minute); got < time.Minute {
					t.Errorf("read twice since, and fenced after %s", got)
				}
			})
		})
	}
}

// The row a start replaced may have been stale or draining, and a list
// without it still on its way: reads failing from then on close it.
func TestAStartRaisesADoubt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &clockRepo{started: time.Now(), lists: model.ClusterMemberLists{Current: &model.ClusterMemberListRow{Epoch: 1, Members: []model.ClusterStoredMember{{ID: "a"}}}}}
		metrics := newFakeMetrics()
		ms, err := newMembership(context.Background(), Params{Repository: r, Self: entity.ClusterMember{ID: "a"}, Metrics: metrics, Fencer: noFencer})
		if err != nil {
			t.Fatal(err)
		}
		// The one read that lands.
		r.set(func() { r.duringRead = func() { r.set(func() { r.failReads = true }) } })
		ms.Start()
		defer ms.Stop()
		synctest.Wait()
		if ms.fenced.Load() {
			t.Fatal("listed, and it does not serve")
		}
		if got := servesFor(ms, time.Minute); got > 4*time.Second || got < 3700*time.Millisecond {
			t.Errorf("fenced after %s, want just under 4 s", got)
		}
		if metrics.fenceCount(FenceUnread) != 1 {
			t.Errorf("fences %v", metrics.fences)
		}
	})
}

// A read right after the doubt may miss a list still being stored: it only
// moves the time to close. And while fenced, a list read opens it at once.
func TestAReadRightAfterADoubtDoesNotSettleIt(t *testing.T) {
	inSync(t, func(ms *membership, r *clockRepo, metrics *fakeMetrics) {
		r.set(func() { r.started = time.Now() })
		// The one read that lands.
		r.set(func() { r.duringRead = func() { r.set(func() { r.failReads = true }) } })
		if got := servesFor(ms, time.Minute); got < 4*time.Second || got > 4500*time.Millisecond {
			t.Errorf("fenced after %s, want 4 s after the read", got)
		}
		r.set(func() { r.failReads = false })
		time.Sleep(1100 * time.Millisecond)
		if ms.fenced.Load() {
			t.Error("a list read names it, and it stays closed")
		}
	})
}

// Reads too slow for a tick do not close it: while in doubt it waits longer
// for one.
func TestASlowReadSettlesADoubt(t *testing.T) {
	inSync(t, func(ms *membership, r *clockRepo, metrics *fakeMetrics) {
		r.set(func() { r.slowRead = 2 * time.Second })
		r.set(func() { r.started = time.Now() })
		if got := servesFor(ms, time.Minute); got < time.Minute {
			t.Errorf("fenced after %s: %v", got, metrics.fences)
		}
		ms.mu.Lock()
		defer ms.mu.Unlock()
		if ms.doubt != nil {
			t.Error("still in doubt")
		}
	})
}

// A slow read judged after one sent later says nothing new: it must not
// disarm the switch that one armed.
func TestAnOlderReadIsNotJudgedAfterANewer(t *testing.T) {
	now := time.Now()
	self := []entity.ClusterMember{{ID: "a"}}
	ms := &membership{self: self[0], t: DefaultTimings, metrics: newFakeMetrics(), fencer: noFencer}
	current := &entity.ClusterMemberList{Epoch: 1, Members: self}
	ms.judge(entity.ClusterMembers{Now: now, Current: current, Next: &entity.ClusterMemberList{Epoch: 2, EffectiveAt: now.Add(time.Hour)}}, stampOf(now))
	if !ms.judge(entity.ClusterMembers{Now: now.Add(-time.Second), Current: current}, stampOf(now.Add(-time.Second))) {
		t.Error("it asks for another read")
	}
	ms.mu.Lock()
	defer ms.mu.Unlock()
	defer ms.disarmLocked()
	if ms.armed != 2 {
		t.Errorf("armed %d", ms.armed)
	}
}

// A second doubt keeps the earlier time to close, and starts the wait to
// open again anew.
func TestASecondDoubtKeepsTheEarlierTime(t *testing.T) {
	inSync(t, func(ms *membership, r *clockRepo, _ *fakeMetrics) {
		r.set(func() { r.failReads = true })
		r.set(func() { r.started = time.Now() })
		time.Sleep(2 * time.Second)
		r.set(func() { r.started = time.Now() })
		if got := servesFor(ms, time.Minute); got > 2500*time.Millisecond {
			t.Errorf("fenced %s after the second", got)
		}
	})
}

// Stopping, with the reads failing, it closes within a lead, not when it gives
// up waiting, and never opens again by itself.
func TestDrainWithFailingReads(t *testing.T) {
	inSync(t, func(ms *membership, r *clockRepo, _ *fakeMetrics) {
		r.set(func() { r.failReads = true })
		start := time.Now()
		ms.Drain(context.Background())
		if took := time.Since(start); took > 4*time.Second || took < 3500*time.Millisecond {
			t.Errorf("closed after %s", took)
		}
		time.Sleep(time.Minute)
		if !ms.fenced.Load() {
			t.Error("opened again while stopping")
		}
	})
	// With the reads fine it waits for the list, however long it takes.
	inSync(t, func(ms *membership, r *clockRepo, _ *fakeMetrics) {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		if ms.Drain(ctx); ms.fenced.Load() {
			t.Error("closed though every read names it")
		}
	})
}

// sleepFor is the machine suspended for d: the clock since boot, and the
// database's, go on; the monotonic one does not.
func sleepFor(ms *membership, r *clockRepo, d time.Duration) {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	start := time.Now()
	booted := ms.now().boot + d
	ms.boot = func() time.Duration { return booted + time.Since(start) }
	r.set(func() { r.ahead += d })
}

// Woken, the instance closes within a tenth of a second, asks at once, and
// opens again if a list still names it.
func TestASuspendedMachineClosesAsItWakes(t *testing.T) {
	inSync(t, func(ms *membership, r *clockRepo, metrics *fakeMetrics) {
		sleepFor(ms, r, 10*time.Second)
		woke := time.Now()
		time.Sleep(200 * time.Millisecond)
		synctest.Wait()
		if took := metrics.lastFence().Sub(woke); took < 0 || took > 110*time.Millisecond {
			t.Errorf("closed %s after waking", took)
		}
		if ms.fenced.Load() || metrics.fenceCount(FenceHeartbeat) != 1 {
			t.Errorf("still listed: fenced %v, fences %v", ms.fenced.Load(), metrics.fences)
		}
	})
	inSync(t, func(ms *membership, r *clockRepo, _ *fakeMetrics) {
		r.set(func() { r.failBeats, r.failReads = true, true })
		sleepFor(ms, r, 10*time.Second)
		if got := servesFor(ms, time.Minute); got > 110*time.Millisecond {
			t.Errorf("no database: served %s after waking", got)
		}
	})
}

// Asleep across a switch that takes it out, too briefly to lapse, it closes
// as it wakes, not when the timer would have fired.
func TestASwitchSleptThrough(t *testing.T) {
	inSync(t, func(ms *membership, r *clockRepo, metrics *fakeMetrics) {
		r.set(func() {
			r.lists.Next = &model.ClusterMemberListRow{Epoch: 2, EffectiveAt: time.Now().Add(2500 * time.Millisecond), Members: []model.ClusterStoredMember{{ID: "b"}}}
		})
		time.Sleep(600 * time.Millisecond) // read, and armed
		r.set(func() { r.failReads = true })
		sleepFor(ms, r, 2*time.Second)
		if got := servesFor(ms, time.Minute); got > 110*time.Millisecond {
			t.Errorf("served %s after waking", got)
		}
		if metrics.fenceCount(FenceNotListed) != 1 {
			t.Errorf("fences %v", metrics.fences)
		}
	})
}

// A beat that lands as the watchdog fires wins: the instance serves on.
func TestABeatAsTheWatchdogFires(t *testing.T) {
	metrics := newFakeMetrics()
	ms := &membership{t: DefaultTimings, metrics: metrics, fencer: noFencer}
	ms.lastBack = ms.now()
	if ms.lapse(); ms.fenced.Load() || ms.lapsed {
		t.Errorf("fenced %v, lapsed %v", ms.fenced.Load(), ms.lapsed)
	}
}

// A switch armed to unfence before the machine slept does not: a list
// published since may leave the instance out.
func TestAnUnfenceArmedBeforeASleep(t *testing.T) {
	inSync(t, func(ms *membership, r *clockRepo, _ *fakeMetrics) {
		r.set(func() {
			r.lists.Current = &model.ClusterMemberListRow{Epoch: 2, Members: []model.ClusterStoredMember{{ID: "b"}}}
			r.lists.Next = &model.ClusterMemberListRow{Epoch: 3, EffectiveAt: time.Now().Add(3 * time.Second), Members: []model.ClusterStoredMember{{ID: "a"}}}
		})
		time.Sleep(600 * time.Millisecond) // read, fenced and armed
		r.set(func() { r.failReads = true })
		sleepFor(ms, r, time.Minute)
		time.Sleep(time.Minute)
		if !ms.fenced.Load() {
			t.Error("it serves by a list read before the sleep")
		}
	})
	// Nor when a beat lands before anything else runs, its doubt overdue.
	metrics := newFakeMetrics()
	ms := &membership{t: DefaultTimings, metrics: metrics, fencer: noFencer}
	ms.fenced.Store(true)
	ms.lastBack = ms.now()
	ms.doubt = &doubt{from: stampOf(time.Now().Add(-time.Minute)), within: ms.t.Lead}
	if ms.switchLocked(); !ms.fenced.Load() {
		t.Error("it serves though a list without it may be in force")
	}
}

// An answer that was on its way while the machine slept says nothing of now:
// neither a beat's nor a read's opens the instance, or keeps it open.
func TestAnswersFromBeforeASleep(t *testing.T) {
	inSync(t, func(ms *membership, r *clockRepo, _ *fakeMetrics) {
		r.set(func() {
			r.duringBeat = func() { r.set(func() { r.failBeats = true }); sleepFor(ms, r, 10*time.Second) }
		})
		time.Sleep(600 * time.Millisecond)
		if got := servesFor(ms, time.Minute); got > 110*time.Millisecond {
			t.Errorf("on a beat's old answer it served %s", got)
		}
	})
	inSync(t, func(ms *membership, r *clockRepo, _ *fakeMetrics) {
		r.set(func() {
			r.duringRead = func() { r.set(func() { r.failBeats = true }); sleepFor(ms, r, 10*time.Second) }
		})
		time.Sleep(600 * time.Millisecond)
		if got := servesFor(ms, time.Minute); got > 110*time.Millisecond {
			t.Errorf("on a read's old answer it served %s", got)
		}
	})
}

// A process that stops inside a read, past FenceAfter, finds the watchdog
// spent: the read's answer must not open it for good.
func TestAReadAfterTheBeatsLapsedDoesNotUnfence(t *testing.T) {
	inSync(t, func(ms *membership, r *clockRepo, metrics *fakeMetrics) {
		r.set(func() {
			r.duringRead = func() { r.set(func() { r.failBeats = true }); time.Sleep(2900 * time.Millisecond) }
		})
		time.Sleep(4 * time.Second)
		ms.judge(entity.ClusterMembers{Now: time.Now(), Current: &entity.ClusterMemberList{Epoch: 1, Members: []entity.ClusterMember{{ID: "a"}}}}, ms.now())
		if !ms.fenced.Load() {
			t.Fatal("a read opened it while its beats fail")
		}
		time.Sleep(time.Minute)
		if !ms.fenced.Load() {
			t.Error("opened with no beat for a minute")
		}
		r.set(func() { r.failBeats = false })
		time.Sleep(1100 * time.Millisecond)
		if ms.fenced.Load() {
			t.Errorf("its beats land and the list names it, and it stays closed: %v", metrics.fences)
		}
	})
}
