// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"context"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
)

// A message the person sent while the task was being prepared reaches the
// agent first, and the task's brief must still follow it.
func TestAMessageAheadOfItsTaskDoesNotStandForIt(t *testing.T) {
	rec := &recorder{}
	a := startAgent(t, rec)
	l := a.readyAsking(rec)
	l.DeliverTask(context.Background(), 43, "a person's message")
	a.expect("session/prompt")
	if l.Pending(43) {
		t.Error("the message stands for the task")
	}
}

func TestATaskClosedWhileItWaitedIsNotStarted(t *testing.T) {
	handed := func(l agentlink.Link, taskID int64) {
		l.DeliverTask(agentlink.WithHandOver(context.Background(), "notstarted", ""), taskID, "go")
	}

	t.Run("behind another turn", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.readyAsking(rec)
		l.DeliverTask(context.Background(), 42, "go")
		first := a.expect("session/prompt")
		handed(l, 43)
		if !l.Pending(43) {
			t.Error("a task waiting its turn is not pending")
		}
		rec.read(func() { rec.goneTasks = map[int64]bool{43: true} })
		a.answer(first, `{"stopReason":"end_turn"}`)
		a.quiet()
		rec.read(func() {
			if len(rec.ongoing) != 1 {
				t.Errorf("marked ongoing: %v, want 42 alone", rec.ongoing)
			}
		})
	})

	t.Run("while its session opens", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.readyAsking(rec)
		a.turn(rec, l, 42, "sess-1", "end_turn")
		handed(l, 43)
		opening := a.expect("session/new")
		rec.read(func() { rec.goneTasks = map[int64]bool{43: true} })
		a.answer(opening, `{"sessionId":"sess-2"}`)
		a.quiet()
		rec.read(func() {
			if len(rec.ongoing) != 1 {
				t.Errorf("marked ongoing: %v, want 42 alone", rec.ongoing)
			}
		})
	})
}

func TestPendingIsNotATurnThatWasStopped(t *testing.T) {
	q := newTurnQueue(func(delivery) {}, func() {})
	if q.pending(1) {
		t.Error("nothing delivered")
	}
	q.restartAfter(2)
	if q.pending(2) {
		t.Error("a restart alone hands nothing over")
	}
	handed := func(content string) { q.queue(delivery{taskID: 1, content: content, handOver: "notstarted"}) }
	q.deliver(1, "a person's message", "", []int64{5})
	if q.pending(1) {
		t.Error("a message alone hands no task over")
	}
	handed("go")
	q.deliver(1, "another message", "", []int64{6})
	if !q.pending(1) {
		t.Error("handed over")
	}
	q.cancel(1)
	if q.pending(1) || !q.owns(1) {
		t.Error("stopped, and still in the queue")
	}
	handed("again")
	if !q.pending(1) {
		t.Error("handed over after the stop")
	}
}

// The turn ahead of a brief may leave the task blocked, asking the person or
// failing. Nobody stopped it, and the agent has yet to be given the task.
func TestABriefBehindATurnOfItsOwnTaskSurvivesItsEnding(t *testing.T) {
	rec := &recorder{}
	a := startAgent(t, rec)
	l := a.readyAsking(rec)
	l.DeliverTask(context.Background(), 43, "a person's message")
	first := a.expect("session/prompt")
	l.DeliverTask(agentlink.WithHandOver(context.Background(), "notstarted", "do it"), 43, "the brief")
	rec.read(func() { rec.blockedTasks = map[int64]bool{43: true} })
	a.answer(first, `{"stopReason":"end_turn"}`)
	a.answer(a.expect("session/prompt"), `{"stopReason":"end_turn"}`)
	a.quiet()
}
