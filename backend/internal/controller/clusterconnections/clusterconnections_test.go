// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clusterconnections

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// fakeStore keeps rows in memory, stamped with its clock as the database
// stamps them, records each call, and fails what it is told to.
type fakeStore struct {
	mu                                   sync.Mutex
	rows                                 map[string]model.ClusterStreamCount
	saves, deletes                       []string
	prunes                               []time.Duration
	saveErr, deleteErr, getErr, pruneErr error
}

func newFakeStore(rows ...model.ClusterStreamCount) *fakeStore {
	s := &fakeStore{rows: map[string]model.ClusterStreamCount{}}
	for _, r := range rows {
		s.rows[r.InstanceID] = r
	}
	return s
}

func (s *fakeStore) SaveClusterStreamCount(_ context.Context, row model.ClusterStreamCount) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.saves = append(s.saves, row.InstanceID)
	if s.saveErr != nil {
		return s.saveErr
	}
	row.UpdatedAt = time.Now()
	s.rows[row.InstanceID] = row
	return nil
}

// DeleteClusterStreamCount fails, as the database would, on a context
// already done.
func (s *fakeStore) DeleteClusterStreamCount(ctx context.Context, instanceID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deletes = append(s.deletes, instanceID)
	if s.deleteErr != nil {
		return s.deleteErr
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	delete(s.rows, instanceID)
	return nil
}

func (s *fakeStore) DeleteClusterStreamCountsOlderThan(_ context.Context, age time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prunes = append(s.prunes, age)
	if s.pruneErr != nil {
		return s.pruneErr
	}
	for id, r := range s.rows {
		if r.UpdatedAt.Before(time.Now().Add(-age)) {
			delete(s.rows, id)
		}
	}
	return nil
}

// ListClusterStreamCounts answers by instance id, with its clock, as the
// repository does.
func (s *fakeStore) ListClusterStreamCounts(context.Context) ([]model.ClusterStreamCount, time.Time, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.getErr != nil {
		return nil, time.Time{}, s.getErr
	}
	var out []model.ClusterStreamCount
	for _, id := range []string{"agentrq-0", "agentrq-1", "agentrq-2"} {
		if r, ok := s.rows[id]; ok {
			out = append(out, r)
		}
	}
	return out, time.Now(), nil
}

func (s *fakeStore) row(id string) (model.ClusterStreamCount, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.rows[id]
	return r, ok
}

func (s *fakeStore) calls() (saves, deletes int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.saves), len(s.deletes)
}

// observed records every observation as "op result".
type observed struct {
	mu  sync.Mutex
	got []string
}

func (o *observed) observe(op, result string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.got = append(o.got, op+" "+result)
}

func (o *observed) list() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]string(nil), o.got...)
}

func local() map[string]int { return map[string]int{"00000000007": 2} }

func newCounts(store Store, o *observed) *Counts {
	return New(Params{InstanceID: "agentrq-0", Store: store, Local: local, Observe: o.observe})
}

// The counts written within FreshFor of the database's clock are summed by
// user; an older or unreadable one lists its instance as missing, and the
// sum partial; one older than ForgetAfter is left out.
func TestCount(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now()
		fresh := func(id, byAccount string, age time.Duration) model.ClusterStreamCount {
			return model.ClusterStreamCount{InstanceID: id, ByAccount: byAccount, UpdatedAt: now.Add(-age)}
		}
		for name, tc := range map[string]struct {
			rows []model.ClusterStreamCount
			want entity.ClusterConnections
		}{
			"every instance fresh": {
				rows: []model.ClusterStreamCount{fresh("agentrq-0", `{"7":2}`, 0), fresh("agentrq-1", `{"7":1,"482467435371298817":3}`, FreshFor)},
				want: entity.ClusterConnections{ByUser: map[string]int{"00000000007": 3, "0Zdhll2UkRl": 3}, Instances: []string{"agentrq-0", "agentrq-1"}, Missing: []string{}},
			},
			"one stale": {
				rows: []model.ClusterStreamCount{fresh("agentrq-0", `{"7":2}`, 0), fresh("agentrq-1", `{"7":1}`, FreshFor+time.Second)},
				want: entity.ClusterConnections{ByUser: map[string]int{"00000000007": 2}, Instances: []string{"agentrq-0"}, Missing: []string{"agentrq-1"}, Partial: true},
			},
			"one unreadable": {
				rows: []model.ClusterStreamCount{fresh("agentrq-0", `{"7":2}`, 0), fresh("agentrq-2", `not json`, 0)},
				want: entity.ClusterConnections{ByUser: map[string]int{"00000000007": 2}, Instances: []string{"agentrq-0"}, Missing: []string{"agentrq-2"}, Partial: true},
			},
			"one gone": {
				rows: []model.ClusterStreamCount{fresh("agentrq-0", `{"7":2}`, 0), fresh("agentrq-1", `{"7":1}`, ForgetAfter+time.Second)},
				want: entity.ClusterConnections{ByUser: map[string]int{"00000000007": 2}, Instances: []string{"agentrq-0"}, Missing: []string{}},
			},
			"none written": {
				want: entity.ClusterConnections{ByUser: map[string]int{}, Instances: []string{}, Missing: []string{}},
			},
		} {
			o := &observed{}
			if got := newCounts(newFakeStore(tc.rows...), o).Count(context.Background()); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("%s: count = %+v, want %+v", name, got, tc.want)
			}
			if got := o.list(); !reflect.DeepEqual(got, []string{"read ok"}) {
				t.Errorf("%s: observed %v", name, got)
			}
		}
	})
}

// A database that cannot be read still answers: this instance's own count,
// marked partial, and the read counted as an error.
func TestCountWhenTheDatabaseCannotBeRead(t *testing.T) {
	store := newFakeStore()
	store.getErr = errors.New("connection refused")
	o := &observed{}
	got := newCounts(store, o).Count(context.Background())
	want := entity.ClusterConnections{ByUser: local(), Instances: []string{"agentrq-0"}, Missing: []string{}, Partial: true}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("count = %+v, want %+v", got, want)
	}
	if got := o.list(); !reflect.DeepEqual(got, []string{"read error"}) {
		t.Errorf("observed %v", got)
	}
}

// Start writes at once and then every WriteEvery; Stop ends the ticker, so
// no write follows it however long the clock runs, and deletes this
// instance's row. The clock is synctest's.
func TestTheWritesTickUntilStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		store := newFakeStore(model.ClusterStreamCount{InstanceID: "agentrq-1", ByAccount: `{}`, UpdatedAt: start})
		o := &observed{}
		c := newCounts(store, o)
		c.Start()
		if saves, _ := store.calls(); saves != 1 {
			t.Fatalf("Start wrote %d times, want once at once", saves)
		}
		if row, _ := store.row("agentrq-0"); row.ByAccount != `{"7":2}` || !row.UpdatedAt.Equal(start) {
			t.Fatalf("first row = %+v", row)
		}

		time.Sleep(2*WriteEvery + time.Second)
		synctest.Wait()
		if saves, _ := store.calls(); saves != 3 {
			t.Fatalf("after two ticks: %d writes, want 3", saves)
		}
		if row, _ := store.row("agentrq-0"); !row.UpdatedAt.Equal(start.Add(2 * WriteEvery)) {
			t.Fatalf("the row was written at %v, want the second tick", row.UpdatedAt)
		}

		c.Stop(context.Background())
		c.Stop(context.Background()) // a second Stop does nothing
		time.Sleep(10 * WriteEvery)
		synctest.Wait()
		if saves, deletes := store.calls(); saves != 3 || deletes != 1 {
			t.Fatalf("after Stop: %d writes, %d deletes; want 3 and 1", saves, deletes)
		}
		_, own := store.row("agentrq-0")
		_, other := store.row("agentrq-1")
		if own || !other {
			t.Errorf("after Stop: own row %v, the other's %v; only this instance's goes", own, other)
		}
		if got, want := o.list(), []string{"write ok", "prune ok", "write ok", "prune ok", "write ok", "prune ok", "delete ok"}; !reflect.DeepEqual(got, want) {
			t.Errorf("observed %v, want %v", got, want)
		}
	})
}

// A failed write or delete is counted and never stops anything: the next
// tick writes again, and the count still answers.
func TestFailuresAreCountedNeverFatal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := newFakeStore()
		store.saveErr = errors.New("disk full")
		store.deleteErr = errors.New("gone")
		store.pruneErr = errors.New("locked")
		o := &observed{}
		c := newCounts(store, o)
		c.Start()
		time.Sleep(WriteEvery)
		synctest.Wait()
		if got := c.Count(context.Background()); got.Partial || len(got.Instances) != 0 {
			t.Errorf("count with nothing written = %+v", got)
		}
		c.Stop(context.Background())
		if got, want := o.list(), []string{"write error", "prune error", "write error", "prune error", "read ok", "delete error"}; !reflect.DeepEqual(got, want) {
			t.Errorf("observed %v, want %v", got, want)
		}
	})
}

// With no Observe, nothing is told and nothing breaks.
func TestNoObserve(t *testing.T) {
	c := New(Params{InstanceID: "agentrq-0", Store: newFakeStore(), Local: local})
	if got := c.Count(context.Background()); got.Partial {
		t.Errorf("count = %+v", got)
	}
}

// Each write prunes the counts not written for ForgetAfter: an instance
// gone without a clean shutdown, whose row would be missing for good.
func TestEachWritePrunesTheGone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := newFakeStore(model.ClusterStreamCount{InstanceID: "agentrq-1", ByAccount: `{}`, UpdatedAt: time.Now()})
		c := newCounts(store, &observed{})
		c.Start()
		defer c.Stop(context.Background())
		if _, ok := store.row("agentrq-1"); !ok {
			t.Fatal("a fresh row was pruned")
		}
		time.Sleep(ForgetAfter + WriteEvery)
		synctest.Wait()
		if _, ok := store.row("agentrq-1"); ok {
			t.Error("a row not written for ForgetAfter was kept")
		}
		if _, ok := store.row("agentrq-0"); !ok {
			t.Error("this instance's own row was pruned")
		}
		if store.prunes[0] != ForgetAfter {
			t.Errorf("pruned older than %v", store.prunes[0])
		}
	})
}

// The delete at Stop has a timeout of its own: shutdown may have spent its
// context draining, and the row must still go.
func TestStopDeletesOnASpentContext(t *testing.T) {
	store := newFakeStore()
	o := &observed{}
	c := newCounts(store, o)
	c.Start()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c.Stop(ctx)
	if _, ok := store.row("agentrq-0"); ok {
		t.Error("the row was kept")
	}
	if got := o.list(); got[len(got)-1] != "delete ok" {
		t.Errorf("observed %v", got)
	}
}
