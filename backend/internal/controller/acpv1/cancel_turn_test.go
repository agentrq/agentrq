// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"bytes"
	"context"
	"testing"
	"time"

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
	// message is waiting and no turn of it runs: nothing is cut, and Send now
	// is not refused.
	t.Run("one not prompted yet is left to run", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		a.answer(a.expect("initialize"), string(fixture(t, "initialize.response.json")))
		a.answer(a.expect("session/new"), `{}`) // no idle session
		l := rec.link(t)
		l.DeliverTask(ctx, 42, "go")
		req := a.expect("session/new")
		if !l.CancelTurn(ctx, 42) {
			t.Fatal("refused over a turn not prompted yet")
		}
		a.answer(req, `{"sessionId":"s-42"}`)
		p := a.expect("session/prompt")
		l.DeliverTask(ctx, 43, "waiting")
		if !l.CancelTurn(ctx, 43) {
			t.Fatal("refused over a turn waiting for the slot")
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
		if !l.CancelTurn(ctx, 42) {
			t.Fatal("refused over a turn not prompted")
		}
		e.mu.Lock()
		s.stopTurn = stop
		e.mu.Unlock()
		a.answer(p, `{"stopReason":"end_turn"}`)
	})
}

// Stopped while its session was opening, which then failed: the agent never
// saw the message, so it is not said to have it, and keeps what the Stop marked.
func TestAMessageStoppedBeforeItsSessionFailedIsNotGiven(t *testing.T) {
	rec := &recorder{}
	a := startAgent(t, rec)
	a.answer(a.expect("initialize"), string(fixture(t, "initialize.response.json")))
	a.answer(a.expect("session/new"), `{}`) // no idle session
	l := rec.link(t)
	l.DeliverTask(agentlink.WithMessages(context.Background(), 1), 42, "go")
	req := a.expect("session/new")
	l.CancelTask(context.Background(), 42)
	a.fail(req, codeInternalError, "no session")
	rec.wait(t, func() bool { return rec.ends(42) == 1 })
	rec.read(func() {
		if len(rec.has) != 0 || len(rec.replies) != 0 {
			t.Fatalf("the agent has %v and said %q, want neither", rec.has, rec.replies)
		}
	})
}

// Send now cancels the turn it found running and no other: the next is not
// prompted until the cancel is out, and its timeout never touches that one.
func TestCancelTurnLeavesTheNextPromptAlone(t *testing.T) {
	shrink(t, &cancelSettleWait, 50*time.Millisecond)
	ctx := context.Background()
	rec := &recorder{}
	a := startAgent(t, rec)
	l := a.ready(rec, `{"sessionId":"idle-1"}`)
	e := l.(*link).e
	l.DeliverTask(ctx, 42, "first")
	first := a.expect("session/prompt")
	l.DeliverTask(ctx, 42, "second")

	// Held where the cancel is sent and its timeout not yet set.
	reached, release := make(chan struct{}), make(chan struct{})
	e.mu.Lock()
	e.permissions["held"] = &pendingPermission{sessionID: "idle-1", settle: func(permissionOutcome, string) bool {
		close(reached)
		<-release
		return true
	}}
	e.mu.Unlock()
	done := make(chan bool, 1)
	go func() { done <- l.CancelTurn(ctx, 42) }()
	a.expect("session/cancel")
	<-reached
	a.answer(first, `{"stopReason":"end_turn"}`)
	rec.wait(t, func() bool { return rec.ends(42) == 1 })
	time.Sleep(100 * time.Millisecond) // time enough to prompt the next, unheld
	e.mu.Lock()
	prompted := e.sessions.byTask[42].stopTurn != nil
	e.mu.Unlock()
	if prompted {
		t.Fatal("the next turn was prompted while the one before was being cancelled")
	}
	close(release)
	if !<-done {
		t.Fatal("no turn to stop")
	}
	second := a.expectPrompt("idle-1", "second")
	time.Sleep(150 * time.Millisecond) // past the cancelled turn's timeout
	if n := rec.ends(42); n != 1 {
		t.Fatalf("%d turns ended, want the second still running", n)
	}
	a.answer(second, `{"stopReason":"end_turn"}`)
	rec.wait(t, func() bool { return rec.ends(42) == 2 })
}

// A turn taken over is running at the agent before it is awaited here, and Send
// now stops it then too.
func TestCancelTurnAsATurnIsTakenOver(t *testing.T) {
	rec := running()
	stopped := false
	rec.onWritten = func() {
		attached := false
		rec.read(func() { attached = len(rec.links) > 0 })
		if attached {
			stopped = rec.link(t).CancelTurn(context.Background(), 42)
		}
	}
	a, _ := takenOver(t, rec)
	if !stopped {
		t.Fatal("no turn to stop")
	}
	a.expect("session/cancel")
	a.caughtUp()
	a.ends(`{"stopReason":"cancelled"}`)
	rec.wait(t, func() bool { return rec.ends(42) == 1 })
}

// Send now takes the mark of the turn it cuts, before the agent answers: a
// line cut meanwhile must not bring that turn back.
func TestCancelTurnTakesTheTurnsMark(t *testing.T) {
	ctx := context.Background()
	rec := &recorder{}
	a := startAgent(t, rec)
	l := a.ready(rec, `{"sessionId":"idle-1"}`)
	l.DeliverTask(ctx, 42, "first")
	first := a.expect("session/prompt")
	marked := func() (n int) {
		rec.read(func() { n = len(rec.cut) })
		return n
	}
	if marked() != 1 {
		t.Fatalf("%d turns marked, want the running one", marked())
	}
	if !l.CancelTurn(ctx, 42) {
		t.Fatal("no turn to stop")
	}
	a.expect("session/cancel")
	if marked() != 0 {
		t.Fatal("the cancelled turn is still marked: it would be carried on")
	}
	a.answer(first, `{"stopReason":"cancelled"}`)
	rec.wait(t, func() bool { return rec.ends(42) == 1 })
}

// Only the cancelled turn's mark is taken: one the next turn has made stays.
func TestCancelTurnLeavesALaterTurnsMark(t *testing.T) {
	ctx := context.Background()
	rec := &recorder{}
	a := startAgent(t, rec)
	l := a.ready(rec, `{"sessionId":"idle-1"}`)
	l.DeliverTask(ctx, 42, "first")
	a.expect("session/prompt")
	rec.read(func() { rec.cut[0].StartedAt = rec.cut[0].StartedAt.Add(time.Second) })
	if !l.CancelTurn(ctx, 42) {
		t.Fatal("no turn to stop")
	}
	a.expect("session/cancel")
	rec.read(func() {
		if len(rec.cut) != 1 {
			t.Errorf("%d turns marked, want the later one", len(rec.cut))
		}
	})
}

// A cancel never overtakes the prompt it cancels.
func TestCancelTurnFollowsItsPrompt(t *testing.T) {
	ctx := context.Background()
	rec := &recorder{}
	a := startAgent(t, rec)
	l := a.ready(rec, `{"sessionId":"idle-1"}`)
	p := l.(*link).e.peer
	send := p.send
	reached, release := make(chan struct{}), make(chan struct{})
	p.send = func(frame []byte) error {
		if bytes.Contains(frame, []byte(`"session/prompt"`)) {
			close(reached)
			<-release
		}
		return send(frame)
	}
	l.DeliverTask(ctx, 42, "first")
	<-reached
	done := make(chan bool, 1)
	go func() { done <- l.CancelTurn(ctx, 42) }()
	time.Sleep(100 * time.Millisecond) // time enough to overtake, unheld
	close(release)
	if m := a.next(); m.Method != "session/prompt" {
		t.Fatalf("%s was sent first, want the prompt", m.Method)
	}
	<-done
}

// A turn that ends while Send now is still taking its mark is not stopped any
// more, and the next is not taken for stopped: a no the agent ends that one
// over still leaves the task waiting for the person.
func TestCancelTurnOfATurnThatJustEndedLeavesTheNextOnesEndAlone(t *testing.T) {
	ctx := context.Background()
	rec, a, l, first := firstTurn(t, agentOpts{})
	l.DeliverTask(ctx, 42, "second")
	e := l.(*link).e

	reached, release := make(chan struct{}), make(chan struct{})
	rec.read(func() { rec.onEndTurn = func() { close(reached); <-release } })
	done := make(chan bool, 1)
	go func() { done <- l.CancelTurn(ctx, 42) }()
	<-reached
	a.answer(first, `{"stopReason":"end_turn"}`)
	// The next turn has got as far as its prompt, which Send now holds back.
	rec.wait(t, func() bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		s := e.sessions.byTask[42]
		return rec.ends(42) == 1 && s.busy && !s.since.IsZero() && s.stopTurn == nil
	})
	time.Sleep(20 * time.Millisecond)
	close(release)
	<-done
	second := a.expect("session/prompt")
	rec.read(func() { rec.denied = "rm x" })
	a.answer(second, `{"stopReason":"cancelled"}`)
	if _, blocked, _ := rec.posted(t, 2); len(blocked) != 1 {
		t.Errorf("blocked %v, want the task to wait for the person", blocked)
	}
}

// The turn that ended meanwhile, with an error, was the person's to stop: it is
// not one the agent ended over their no, and what it still asks is answered.
func TestCancelTurnOfATurnThatJustFailedIsThePersonsStop(t *testing.T) {
	rec, a, l, first := firstTurn(t, agentOpts{})
	e := l.(*link).e
	settled := make(chan struct{})
	e.mu.Lock()
	e.permissions["left"] = &pendingPermission{sessionID: e.sessions.byTask[42].id, settle: func(permissionOutcome, string) bool {
		close(settled)
		return true
	}}
	e.mu.Unlock()
	reached, release := make(chan struct{}), make(chan struct{})
	rec.read(func() {
		rec.denied = "rm x"
		rec.onEndTurn = func() { close(reached); <-release }
	})
	done := make(chan bool, 1)
	go func() { done <- l.CancelTurn(context.Background(), 42) }()
	<-reached
	a.fail(first, codeInternalError, "it broke")
	rec.wait(t, func() bool { return rec.ends(42) == 1 })
	close(release)
	<-done
	select {
	case <-settled:
	case <-time.After(5 * time.Second):
		t.Error("the request the turn left open is never answered")
	}
	if replies, blocked, _ := rec.posted(t, 1); len(replies) != 0 || len(blocked) != 0 {
		t.Errorf("posted %q, blocked %v, want neither", replies, blocked)
	}
}
