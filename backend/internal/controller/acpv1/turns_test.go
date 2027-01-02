// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"fmt"
	"slices"
	"sync"
	"testing"
)

// starts records the turns a queue starts, as "<task><content>", and how
// often it asked for work.
type starts struct {
	mu    sync.Mutex
	got   []string
	rooms int
	queue *turnQueue
}

func newStarts() *starts {
	s := &starts{}
	s.queue = newTurnQueue(func(d delivery) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.got = append(s.got, fmt.Sprintf("%d%s", d.taskID, d.content))
	}, func() { s.mu.Lock(); s.rooms++; s.mu.Unlock() })
	return s
}

func (s *starts) started() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := slices.Clone(s.got)
	slices.Sort(out)
	return out
}

func (s *starts) roomAsks() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rooms
}

// waitStarted waits until exactly the turns want have started, in any order.
func (s *starts) waitStarted(t *testing.T, want ...string) {
	t.Helper()
	slices.Sort(want)
	waitFor(t, func() bool { return slices.Equal(s.started(), want) })
}

func (s *starts) numbers(t *testing.T, active, queued int) {
	t.Helper()
	s.queue.mu.Lock()
	a, q := s.queue.active, s.queue.waiting.Len()
	s.queue.mu.Unlock()
	if a != active || q != queued {
		t.Fatalf("numbers were (active %d, queued %d), want (%d, %d)", a, q, active, queued)
	}
	if free := s.queue.free(); free != (active == 0 && queued == 0) {
		t.Fatalf("free() = %v with %d active and %d queued", free, active, queued)
	}
}

func TestTurnQueue(t *testing.T) {
	t.Run("a delivery starts at once when a slot is free", func(t *testing.T) {
		s := newStarts()
		s.queue.deliver(1, "a", "", nil)
		s.waitStarted(t, "1a")
		s.numbers(t, 1, 0)
	})

	t.Run("a second task waits for the slot", func(t *testing.T) {
		s := newStarts()
		s.queue.deliver(1, "a", "", nil)
		s.queue.deliver(2, "b", "", nil)
		s.waitStarted(t, "1a")
		s.numbers(t, 1, 1)
		s.queue.finish(1)
		s.waitStarted(t, "1a", "2b")
		s.numbers(t, 1, 0)
	})

	t.Run("a second message for a running task waits behind the tasks already waiting", func(t *testing.T) {
		s := newStarts()
		s.queue.deliver(1, "a", "", nil)
		s.queue.deliver(1, "b", "", nil)
		s.queue.deliver(2, "c", "", nil)
		s.waitStarted(t, "1a")
		s.numbers(t, 1, 1)
		s.queue.finish(1)
		s.waitStarted(t, "1a", "2c")
		s.numbers(t, 1, 1)
		s.queue.finish(2)
		s.waitStarted(t, "1a", "2c", "1b")
	})

	t.Run("a byte-identical repeat for a queued task is dropped", func(t *testing.T) {
		s := newStarts()
		s.queue.deliver(1, "a", "", nil)
		s.queue.deliver(1, "a", "", nil)
		s.waitStarted(t, "1a")
		s.queue.finish(1)
		s.numbers(t, 0, 0)
		if s.queue.owns(1) {
			t.Fatal("the task still had a chain after its only turn finished; the repeat was queued")
		}
	})

	t.Run("the same text after the task finished runs again", func(t *testing.T) {
		s := newStarts()
		s.queue.deliver(1, "a", "", nil)
		s.waitStarted(t, "1a")
		s.queue.finish(1)
		s.queue.deliver(1, "a", "", nil)
		s.waitStarted(t, "1a", "1a")
	})

	t.Run("turns run strictly one at a time, in the order they came", func(t *testing.T) {
		s := newStarts()
		for i := int64(1); i <= 3; i++ {
			s.queue.deliver(i, "x", "", nil)
		}
		s.waitStarted(t, "1x")
		s.numbers(t, 1, 2)
		s.queue.finish(1)
		s.waitStarted(t, "1x", "2x")
		s.numbers(t, 1, 1)
		s.queue.finish(2)
		s.waitStarted(t, "1x", "2x", "3x")
		s.numbers(t, 1, 0)
		s.queue.finish(3)
		s.numbers(t, 0, 0)
	})

	t.Run("a cancel skips what was queued before it and not what came after", func(t *testing.T) {
		s := newStarts()
		s.queue.deliver(1, "a", "", nil) // seq 1
		if !s.queue.cancel(1) {
			t.Fatal("cancel reported no turn for a task with one running")
		}
		s.queue.deliver(1, "b", "", nil) // seq 3
		if !s.queue.cancelledSince(1, 1) {
			t.Error("the delivery queued before the cancel was not skipped")
		}
		if s.queue.cancelledSince(1, 3) {
			t.Error("the delivery queued after the cancel was skipped")
		}
	})

	t.Run("a cancel for a task with nothing queued records nothing", func(t *testing.T) {
		s := newStarts()
		if s.queue.cancel(7) {
			t.Fatal("cancel reported a turn for a task the queue never saw")
		}
		if s.queue.owns(7) || s.queue.cancelledSince(7, 0) {
			t.Fatal("a cancel for an unknown task left something behind")
		}
	})

	t.Run("a freed slot with nothing waiting asks for work", func(t *testing.T) {
		s := newStarts()
		s.queue.deliver(1, "a", "", nil)
		s.waitStarted(t, "1a")
		s.queue.finish(1)
		if got := s.roomAsks(); got != 1 {
			t.Fatalf("the queue asked for work %d times, want once", got)
		}
	})

	t.Run("a freed slot with a turn waiting asks for nothing", func(t *testing.T) {
		s := newStarts()
		s.queue.deliver(1, "a", "", nil)
		s.queue.deliver(2, "b", "", nil)
		s.queue.finish(1)
		if got := s.roomAsks(); got != 0 {
			t.Fatalf("the queue asked for work %d times, want none while a turn waits", got)
		}
	})

	t.Run("nothing is kept about finished tasks", func(t *testing.T) {
		s := newStarts()
		for i := int64(1); i <= 300; i++ {
			s.queue.deliver(i, "x", "", nil)
			s.queue.cancel(i)
			s.queue.finish(i)
		}
		s.queue.mu.Lock()
		n := len(s.queue.chains)
		s.queue.mu.Unlock()
		if n != 0 {
			t.Fatalf("%d chains were kept for 300 finished tasks, want none", n)
		}
	})
}

func TestLinkMachineSession(t *testing.T) {
	l := &link{e: &engineV1{c: newConnection("A", 100, "user-1", bridgeMeta{session: 7})}}
	if got := l.MachineSession(); got != 7 {
		t.Errorf("MachineSession = %d, want 7", got)
	}
}

// Archiving a workspace stops every turn its links hold.
func TestLinkTasks(t *testing.T) {
	s := newStarts()
	l := &link{e: &engineV1{q: s.queue}}
	s.queue.deliver(2, "a", "", nil)
	s.queue.deliver(1, "b", "", nil)
	got := l.Tasks()
	slices.Sort(got)
	if !slices.Equal(got, []int64{1, 2}) {
		t.Errorf("running and queued: %v", got)
	}
	s.queue.finish(2)
	s.waitStarted(t, "2a", "1b")
	s.queue.finish(1)
	if got := l.Tasks(); len(got) != 0 {
		t.Errorf("after both ended: %v", got)
	}
}
