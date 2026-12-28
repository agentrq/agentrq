// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package access

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

type numberStore struct {
	mu    sync.Mutex
	all   map[int64]int64
	fail  error
	asked []int64
	seen  []base.Connection
}

func (s *numberStore) RaiseAgentTokenNumber(_ context.Context, userID int64, _, _ time.Time, ask []int64) (int64, error) {
	s.asked = ask
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail != nil {
		return 0, s.fail
	}
	s.all[userID]++
	return s.all[userID], nil
}

func (s *numberStore) RaiseAgentTokenNumberSeen(ctx context.Context, userID int64, heardSince, calmSince time.Time, ask []int64, seen []base.Connection) (int64, error) {
	s.seen = seen
	return s.RaiseAgentTokenNumber(ctx, userID, heardSince, calmSince, ask)
}

func (s *numberStore) ListAgentTokenNumbers(context.Context) (map[int64]int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.all), s.fail
}

func (s *numberStore) AgentTokenNumber(_ context.Context, userID int64) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.all[userID], s.fail
}

func closedChan(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

func TestNumbers(t *testing.T) {
	ctx, account := context.Background(), monoflake.ID(5).String()
	store := &numberStore{all: map[int64]int64{9: 2}}
	n := NewNumbers(store)
	if err := n.Load(ctx); err != nil || n.Of(monoflake.ID(9).String()) != 2 || n.Of(account) != 0 {
		t.Fatalf("read %v, %d and %d", err, n.Of(monoflake.ID(9).String()), n.Of(account))
	}
	waiting := n.Raised(account, 0)
	if closedChan(waiting) {
		t.Fatal("ended before anybody left")
	}
	if err := n.Raise(ctx, 5, 7, 8); err != nil || !slices.Equal(store.asked, []int64{7, 8}) || n.Of(account) != 1 || !closedChan(waiting) {
		t.Fatalf("raised: %v, number %d, told %v", err, n.Of(account), closedChan(waiting))
	}
	// Asked about an older number: ended already.
	if !closedChan(n.Raised(account, 0)) || closedChan(n.Raised(account, 1)) {
		t.Error("told wrongly of an older or the present number")
	}

	// A read that began before a raise lowers nothing.
	store.all[5] = 0
	if err := n.Load(ctx); err != nil || n.Of(account) != 1 {
		t.Errorf("lowered to %d, %v", n.Of(account), err)
	}

	// Asked for now, another server's raise is read at once.
	store.mu.Lock()
	store.all[5] = 2
	store.mu.Unlock()
	if got, err := n.Read(ctx, account); err != nil || got != 2 || n.Of(account) != 2 {
		t.Errorf("read now: %d, %d, %v", got, n.Of(account), err)
	}

	// A token made under a number this server has not read proves it, and is
	// not told of it later.
	ahead := n.Raised(account, 3)
	if n.Of(account) != 3 || closedChan(ahead) {
		t.Errorf("a token made under 3: known %d, told %v", n.Of(account), closedChan(ahead))
	}
	store.mu.Lock()
	store.all[5] = 3
	store.mu.Unlock()
	if _, err := n.Read(ctx, account); err != nil || closedChan(ahead) {
		t.Errorf("told of the raise it was made after: %v", err)
	}

	// Another server's raise is read in its time.
	waiting = n.Raised(account, 3)
	store.mu.Lock()
	store.all[5] = 4
	store.mu.Unlock()
	run, stop := context.WithCancel(ctx)
	done := n.Start(run, time.Millisecond)
	select {
	case <-waiting:
	case <-time.After(5 * time.Second):
		t.Error("never read")
	}
	// A read that fails is read again.
	store.mu.Lock()
	store.fail = errors.New("down")
	store.mu.Unlock()
	time.Sleep(20 * time.Millisecond)
	stop()
	<-done

	if err := n.Raise(ctx, 5); err == nil || n.Of(account) != 4 {
		t.Errorf("a raise that was not stored: %v, number %d", err, n.Of(account))
	}
	if _, err := n.Read(ctx, account); err == nil {
		t.Error("an unreadable number was answered")
	}
	if err := n.Load(ctx); err == nil {
		t.Error("a failed read answered none")
	}
}

// A raise made in the caller's write is learnt once it is committed, and read.
func TestRaiseIn(t *testing.T) {
	ctx, account := context.Background(), monoflake.ID(5).String()
	store := &numberStore{all: map[int64]int64{}}
	n := NewNumbers(store)
	raise := func(heardSince, calmSince time.Time) (int64, error) {
		if !heardSince.Before(time.Now()) || !calmSince.Before(heardSince) {
			t.Errorf("since %v and %v", heardSince, calmSince)
		}
		return store.RaiseAgentTokenNumber(ctx, 5, heardSince, calmSince, nil)
	}
	if err := n.RaiseIn(ctx, 5, raise); err != nil || n.Of(account) != 0 {
		t.Fatalf("%v, learnt before the commit: %d", err, n.Of(account))
	}
	n.Refresh(ctx)
	if n.Of(account) != 1 {
		t.Errorf("read %d", n.Of(account))
	}
	down := errors.New("down")
	if err := n.RaiseIn(ctx, 5, func(time.Time, time.Time) (int64, error) { return 0, down }); !errors.Is(err, down) {
		t.Errorf("%v", err)
	}
}

// Each number learned to have gone up is told of once, before it reads as
// raised.
func TestOnRaise(t *testing.T) {
	ctx, account := context.Background(), monoflake.ID(5).String()
	store := &numberStore{all: map[int64]int64{5: 1}}
	n := NewNumbers(store)
	var told []int64
	n.OnRaise = func(userID int64) { told = append(told, userID) }
	for range 2 {
		if err := n.Load(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if err := n.Raise(ctx, 5); err != nil || n.Of(account) != 2 || !slices.Equal(told, []int64{5, 5}) {
		t.Errorf("%v, number %d, told of %v", err, n.Of(account), told)
	}
	// Told of one raised in the caller's write before it is read.
	raise := func(time.Time, time.Time) (int64, error) { return 3, nil }
	if err := n.RaiseIn(ctx, 6, raise); err != nil || !slices.Equal(told, []int64{5, 5, 6}) {
		t.Errorf("%v, told of %v", err, told)
	}
}

func TestRaisingWithWhatWasSeen(t *testing.T) {
	store := &numberStore{all: map[int64]int64{}}
	n := NewNumbers(store)
	seen := []base.Connection{{MachineID: 1, Since: time.Now()}}
	if err := n.RaiseSeen(t.Context(), 5, []int64{2}, seen); err != nil || len(store.seen) != 1 || !slices.Equal(store.asked, []int64{2}) || n.Of(monoflake.ID(5).String()) != 1 {
		t.Errorf("%v: seen %v, asked %v", err, store.seen, store.asked)
	}
	store.fail = errors.New("down")
	if err := n.RaiseSeen(t.Context(), 5, nil, seen); !errors.Is(err, store.fail) {
		t.Errorf("unstored: %v", err)
	}
}
