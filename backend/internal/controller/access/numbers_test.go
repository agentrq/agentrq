// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package access

import (
	"context"
	"errors"
	"maps"
	"sync"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"
)

type numberStore struct {
	mu   sync.Mutex
	all  map[int64]int64
	fail error
}

func (s *numberStore) RaiseAgentTokenNumber(_ context.Context, userID int64) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail != nil {
		return 0, s.fail
	}
	s.all[userID]++
	return s.all[userID], nil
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
	if err := n.Raise(ctx, 5); err != nil || n.Of(account) != 1 || !closedChan(waiting) {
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
	if got := n.Read(ctx, account); got != 2 || n.Of(account) != 2 {
		t.Errorf("read now: %d, %d", got, n.Of(account))
	}

	// Another server's raise is read in its time.
	waiting = n.Raised(account, 2)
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
	if got := n.Read(ctx, account); got != 4 {
		t.Errorf("unreadable, it answered %d, want what it knows", got)
	}
	if err := n.Load(ctx); err == nil {
		t.Error("a failed read answered none")
	}
}
