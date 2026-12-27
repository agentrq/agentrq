// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"context"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
)

// Send now ends the running turn alone: what is queued behind it goes next,
// in its order, and is the agent's.
func TestCancelTurn(t *testing.T) {
	ctx := context.Background()
	message := func(id int64) context.Context { return agentlink.WithMessages(ctx, id) }

	t.Run("the queued messages go next", func(t *testing.T) {
		rec := &recorder{}
		a := startAgentWith(t, rec, agentOpts{newer: true})
		a.control(`{"agentrqBridge":"turn"}`)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		if l.CancelTurn(ctx, 42) {
			t.Fatal("stopped a turn of a task the link never had")
		}
		l.DeliverTask(message(1), 42, "first")
		p := a.expect("session/prompt")
		l.DeliverTask(message(2), 42, "second")
		l.DeliverTask(message(3), 42, "third")
		if !l.CancelTurn(ctx, 42) {
			t.Fatal("no turn to stop mid-turn")
		}
		a.expectParams("session/cancel", `{"sessionId":"idle-1"}`)
		a.answer(p, `{"stopReason":"cancelled"}`)
		a.answer(a.expectPrompt("idle-1", "second"), `{"stopReason":"end_turn"}`)
		a.answer(a.expectPrompt("idle-1", "third"), `{"stopReason":"end_turn"}`)
		rec.wait(t, hasMessages(rec, 1, 2, 3))
		a.quiet()
	})

	t.Run("answered with an error, it is still the person's own stop", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		l.DeliverTask(ctx, 42, "first")
		p := a.expect("session/prompt")
		l.CancelTurn(ctx, 42)
		a.expectParams("session/cancel", `{"sessionId":"idle-1"}`)
		a.fail(p, codeInternalError, "request cancelled")
		rec.wait(t, func() bool { return rec.ends(42) == 1 })
		rec.read(func() {
			if len(rec.replies) != 0 {
				t.Fatalf("replies were %q, want none", rec.replies)
			}
		})
	})

	// Its session still opening, or queued behind another task's turn, a
	// message is waiting and no turn of it runs.
	t.Run("one not prompted yet is left to run", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		a.answer(a.expect("initialize"), string(fixture(t, "initialize.response.json")))
		a.answer(a.expect("session/new"), `{}`) // no idle session
		l := rec.link(t)
		l.DeliverTask(ctx, 42, "go")
		req := a.expect("session/new")
		if l.CancelTurn(ctx, 42) {
			t.Fatal("stopped a turn not prompted yet")
		}
		a.answer(req, `{"sessionId":"s-42"}`)
		p := a.expect("session/prompt")
		l.DeliverTask(ctx, 43, "waiting")
		if l.CancelTurn(ctx, 43) {
			t.Fatal("stopped a turn still waiting for the slot")
		}
		a.answer(p, `{"stopReason":"end_turn"}`)
		a.answer(a.expect("session/new"), `{"sessionId":"s-43"}`)
		a.answer(a.expectPrompt("s-43", "waiting"), `{"stopReason":"end_turn"}`)
	})

	// The session is busy before its turn is prompted, as while the task is
	// marked started.
	t.Run("a busy session not prompted", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		e := l.(*link).e
		l.DeliverTask(ctx, 42, "go")
		p := a.expect("session/prompt")
		e.mu.Lock()
		s := e.sessions.byTask[42]
		stop := s.stopTurn
		s.stopTurn = nil
		e.mu.Unlock()
		if l.CancelTurn(ctx, 42) {
			t.Fatal("stopped a turn not prompted")
		}
		e.mu.Lock()
		s.stopTurn = stop
		e.mu.Unlock()
		a.answer(p, `{"stopReason":"end_turn"}`)
	})
}
