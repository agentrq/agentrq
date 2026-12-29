// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
package acpv1

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
)

// engineOf is the engine behind the recorder's one link, and task 42's session.
func engineOf(t *testing.T, rec *recorder) (*engineV1, *session) {
	t.Helper()
	e := rec.link(t).(*link).e
	return e, e.busySession(42)
}

// The second look for a Stop asks the agent again, and leaves what the person
// wrote after the Stop in the queue.
func TestSecondLookKeepsNewerMessages(t *testing.T) {
	rec := running()
	a, l := takenOver(t, rec)
	a.caughtUp()
	e, s := engineOf(t, rec)
	taken := &takenTurn{turn: *e.turnOf(s), s: s, seq: 1}
	rec.MarkAgentTurn(context.Background(), 42, time.Time{})
	e.heedStop(taken)
	a.expect("session/cancel")
	l.DeliverTask(context.Background(), 42, "newer than the Stop")
	e.heedStop(taken)
	a.expect("session/cancel")
	a.ends(`{"stopReason":"cancelled"}`)
	if p := a.expect("session/prompt"); !json.Valid(p.Params) {
		t.Fatalf("prompted with %s", p.Params)
	}
	(&turnQueue{chains: map[int64]*chain{}}).cancelTurn(42, 1) // a task with nothing queued: nothing to mark
}

// A turn whose end is being posted is its own connection's to finish.
func TestTurnBeingPostedIsNotLeft(t *testing.T) {
	rec := &recorder{}
	askingMidTurn(t, rec, true)
	e, s := engineOf(t, rec)
	if e.leavingTurn(errServerShutdown) != s {
		t.Fatal("a running turn is not left to the next server")
	}
	if !e.startWriting(s) {
		t.Fatal("the connection does not stand")
	}
	defer e.writing.Done()
	if e.leavingTurn(errServerShutdown) != nil {
		t.Fatal("a turn whose end is being posted was left, and its post cancelled")
	}
}

// A turn nobody could take over, its task taken from the agent, ends where it ran.
func TestTurnNobodyCanTakeEndsHere(t *testing.T) {
	rec := &recorder{}
	a := askingMidTurn(t, rec, true)
	rec.read(func() { rec.unmovable = true })
	a.hub.CloseAll("bye")
	rec.gone(t)
	rec.read(func() {
		if rec.ends(42) != 1 || len(rec.left) != 0 || len(rec.closed) != 1 {
			t.Fatalf("%d footers, left %v, cards closed %q; want its end", rec.ends(42), rec.left, rec.closed)
		}
	})
}

// Only the leaving turn's cards stay open: another session's are closed.
func TestOnlyTheLeavingTurnKeepsItsCards(t *testing.T) {
	rec := &recorder{}
	a := askingMidTurn(t, rec, true)
	e, _ := engineOf(t, rec)
	e.mu.Lock()
	e.permissions["other"] = &pendingPermission{sessionID: "other", settle: func(permissionOutcome, string) bool { return true }}
	e.mu.Unlock()
	a.hub.CloseAll("bye")
	rec.gone(t)
	rec.wait(t, func() bool { return slices.Equal(rec.closed, []string{"other"}) })

	for task, want := range map[int64]error{42: agentlink.ErrTurnMoves, 43: errPeerClosed} {
		ctx, end := context.WithCancelCause(context.Background())
		own, done := e.waiting(ctx, task)
		end(agentlink.ErrTurnMoves)
		<-own.Done()
		if got := context.Cause(own); !errors.Is(got, want) {
			t.Errorf("task %d hears %v, want %v", task, got, want)
		}
		done()
	}
}

// A replayed request says whether its call has a verdict it never acted on.
func TestReplayedRequestSaysItWasAnswered(t *testing.T) {
	for status, want := range map[string]bool{"allowed": true, "denied": true, "pending": false, "completed": false} {
		rec := running()
		rec.past.Calls = map[string][]agentlink.TakenCall{"c9": {{Row: 7, Status: status}}}
		a, _ := takenOver(t, rec)
		a.write(`{"jsonrpc":"2.0","id":"1:5","method":"session/request_permission",` + askLs)
		rec.wait(t, func() bool { return len(rec.takenAsks) == 1 })
		rec.read(func() {
			if rec.takenAsks[0].Answered != want {
				t.Errorf("a call %s is answered: %v, want %v", status, rec.takenAsks[0].Answered, want)
			}
		})
	}
}

// A question that names its prompt and no session is asked in the turn's task,
// before a move and after it.
func TestQuestionAboutThePrompt(t *testing.T) {
	ask := func(id string) string {
		return `{"jsonrpc":"2.0","id":"q","method":"elicitation/create","params":{"requestId":` + id + `,"mode":"form","message":"Which?","requestedSchema":{"type":"object"}}}`
	}
	asked := func(t *testing.T, rec *recorder) {
		t.Helper()
		rec.wait(t, func() bool { return len(rec.questions) == 1 })
		rec.read(func() {
			if rec.questions[0].taskID != 42 || len(rec.humanTasks) != 0 {
				t.Fatalf("asked %+v, tasks made %q; want it in task 42", rec.questions, rec.humanTasks)
			}
		})
	}
	t.Run("before", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		a.ready(rec, `{"sessionId":"s1"}`).DeliverTask(context.Background(), 42, "go")
		a.write(ask(string(a.expect("session/prompt").ID)))
		asked(t, rec)
	})
	t.Run("after", func(t *testing.T) {
		rec := running()
		rec.openQuestion = &agentlink.TakenQuestion{ID: "q1"}
		a, _ := takenOver(t, rec)
		a.write(ask("0"))
		asked(t, rec)
		rec.read(func() {
			if rec.questions[0].q.Card != rec.openQuestion {
				t.Fatalf("asked %+v, want it on the open card", rec.questions[0].q)
			}
		})
	})
}

// A link says its turn is being replayed until the bridge has caught up, and
// that an answer reaches the agent only while a socket is there.
func TestReplaysAndReaches(t *testing.T) {
	rec := running()
	a, l := takenOver(t, rec)
	e, _ := engineOf(t, rec)
	if !l.(*link).Replays(42) || l.(*link).Replays(43) || !e.c.reaches() {
		t.Fatal("task 42 is not being replayed, or 43 is, or nothing is reached")
	}
	a.caughtUp()
	waitFor(t, func() bool { return !l.(*link).Replays(42) })
	a.drop()
	waitFor(t, func() bool { return !e.c.reaches() })
}

// Turns left running are looked at once their agents had time to be back,
// unless the connection is over by then.
func TestLeftTurnsAreClosedLater(t *testing.T) {
	shrink(t, &turnOfferWait, 20*time.Millisecond)
	shrink(t, &graceWindow, 30*time.Millisecond)
	rec := &recorder{}
	startAgent(t, rec).ready(rec, `{"sessionId":"s1"}`)
	rec.wait(t, func() bool { return rec.leftClosed == 1 })
}

// A bridge that gave its turn up names the connection that still holds it, which
// is ended at once, so that the task is carried on here rather than waited for.
func TestConnectionWithNoOfferEndsTheOneBefore(t *testing.T) {
	rec := &recorder{}
	a := askingMidTurn(t, rec, true)
	a.drop()
	b := a.again()
	b.control(`{"agentrqBridge":"turn","connectionId":"` + a.connID + `"}`)
	b.answer(b.expect("initialize"), string(fixture(t, "initialize.response.json")))
	rec.gone(t)
	for {
		if m := b.next(); m.Method == "session/prompt" {
			break // carried on
		} else if len(m.ID) > 0 && m.Method != "" {
			b.answer(m, `{"sessionId":"old-1"}`)
		}
	}
	rec.read(func() {
		if len(rec.replies) != 0 {
			t.Fatalf("posted %q, want no word of the move", rec.replies)
		}
	})
}

// A turn stopped on its way here is asked nothing again as it is replayed.
func TestStoppedTurnIsAskedNothingAgain(t *testing.T) {
	rec := running()
	rec.past.Calls = map[string][]agentlink.TakenCall{"c9": {{Row: 7, Status: "cancelled"}}}
	rec.onAttach = func(agentlink.Link) { rec.MarkAgentTurn(context.Background(), 42, time.Time{}) }
	a, _ := takenOver(t, rec)
	a.write(`{"jsonrpc":"2.0","id":"1:5","method":"session/request_permission",` + askLs)
	a.write(`{"jsonrpc":"2.0","id":"1:6","method":"elicitation/create","params":{"sessionId":"old-1","mode":"form","message":"Which?","requestedSchema":{"type":"object"}}}`)
	got := map[string]string{}
	for len(got) < 2 {
		if m := a.next(); m.Method == "" {
			got[string(m.ID)] = string(m.Result)
		}
	}
	if got[`"1:5"`] != `{"outcome":{"outcome":"cancelled"}}` || got[`"1:6"`] != `{"action":"cancel"}` {
		t.Fatalf("answered %v, want both cancelled", got)
	}
	rec.read(func() {
		if len(rec.permissions) != 0 || len(rec.questions) != 0 || len(rec.takenAsks) != 0 {
			t.Fatalf("asked %+v and %+v, want nothing", rec.permissions, rec.questions)
		}
	})
}

// A call closed while its agent was away is running again, and then ends.
func TestCallClosedMeanwhileGoesOn(t *testing.T) {
	rec := running()
	rec.past.Calls = map[string][]agentlink.TakenCall{"c1": {{Row: 7, Status: "cancelled"}}}
	a, _ := takenOver(t, rec)
	update := func(kind, status string) {
		a.write(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"old-1","update":{"sessionUpdate":"` + kind + `","toolCallId":"c1","title":"make","kind":"execute","status":"` + status + `"}}}`)
	}
	update("tool_call", "in_progress")
	update("tool_call_update", "in_progress")
	a.caughtUp()
	update("tool_call_update", "completed")
	rec.wait(t, func() bool { return slices.Equal(rec.callStatus, []string{"7|running", "7|completed"}) })
}

// An offer that came as the wait for it ran out is still answered.
func TestOfferAsTheWaitRunsOut(t *testing.T) {
	rec := &recorder{}
	a := startAgentWith(t, rec, agentOpts{newer: true})
	a.control(`{"agentrqBridge":"turn"}`)
	a.ready(rec, `{"sessionId":"s1"}`)
	e := rec.link(t).(*link).e
	e.mu.Lock()
	e.offerDecided = false
	e.mu.Unlock()
	a.control(offerOf("gone"))
	waitFor(t, func() bool { return len(e.offers) == 1 })
	e.decideOffer("")
	if a.told() {
		t.Fatal("an offer nobody waited for was taken")
	}
}

// A turn whose own end is being posted as the connection ends gets no second
// one.
func TestTurnBeingPostedEndsOnce(t *testing.T) {
	rec := &recorder{}
	a := askingMidTurn(t, rec, true)
	e, s := engineOf(t, rec)
	if !e.startWriting(s) {
		t.Fatal("the connection does not stand")
	}
	endAll(errServerShutdown)(a.hub)
	time.AfterFunc(20*time.Millisecond, e.writing.Done)
	rec.gone(t)
	rec.read(func() {
		if len(rec.replies) != 0 || rec.ends(42) != 0 {
			t.Fatalf("teardown posted %q and %d footers", rec.replies, rec.ends(42))
		}
	})
}

// A connection that is over is waited for until its engine has stopped, and
// found by its own account alone.
func TestSupersedeWaitsForOneAlreadyOver(t *testing.T) {
	h := NewHub()
	old, _ := h.admit(100, "user-1", "t", bridgeMeta{})
	c, _ := h.admit(100, "user-1", "t", bridgeMeta{})
	stopped := old.engineRunning()
	old.End(errGraceExpired)
	waitFor(t, func() bool { _, ok := h.lookup(old.ID(), 100, "user-1", ""); return !ok })
	if _, ok := h.stillEnding(old.ID(), 100, "user-2", ""); ok {
		t.Fatal("another account found it")
	}
	done := make(chan struct{})
	go func() { h.supersede(c, old.ID()); close(done) }()
	select {
	case <-done:
		t.Fatal("did not wait for the engine to stop")
	case <-time.After(30 * time.Millisecond):
	}
	close(stopped)
	<-done
	waitFor(t, func() bool { _, ok := h.stillEnding(old.ID(), 100, "user-1", ""); return !ok })
	h.supersede(c, "unknown")
}

// A call whose request was withdrawn keeps its verdict through a move.
func TestWithdrawnCallKeepsItsVerdict(t *testing.T) {
	rec := running()
	rec.past.Calls = map[string][]agentlink.TakenCall{"c1": {{Row: 7, Status: "cancelled"}}}
	rec.past.Asked = map[string]bool{"old-1:c1": true, "other:c2": true}
	a, l := takenOver(t, rec)
	a.write(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"old-1","update":{"sessionUpdate":"tool_call","toolCallId":"c1","title":"make","kind":"execute","status":"failed"}}}`)
	a.sync(l)
	rec.read(func() {
		if len(rec.callStatus) != 0 {
			t.Fatalf("moved %q, want the row left cancelled", rec.callStatus)
		}
	})
	if !l.(*link).Runs(42) || l.(*link).Runs(43) {
		t.Fatal("want task 42, and it alone, to be run")
	}
}

// The idle tasks of a connection its bridge replaced are settled once the
// bridge had time to be back.
func TestReplacedConnectionSettlesItsIdleTasks(t *testing.T) {
	shrink(t, &graceWindow, 30*time.Millisecond)
	rec := &recorder{}
	a := startAgent(t, rec)
	l := a.ready(rec, `{"sessionId":"s1"}`)
	l.DeliverTask(context.Background(), 42, "go")
	a.answer(a.expect("session/prompt"), `{"stopReason":"end_turn"}`)
	waitFor(t, func() bool { return l.(*link).e.busySession(42) == nil })
	l.(*link).e.c.End(errReplaced)
	rec.wait(t, func() bool { return len(rec.ended) == 1 })
}

// endsFor is an Authenticator whose one token stops holding when gone closes.
type endsFor struct{ gone chan struct{} }

func (endsFor) WorkspaceForToken(context.Context, string) (int64, string, error) {
	return 100, "user-1", nil
}
func (endsFor) Member(string) (string, bool)                   { return "", true }
func (a endsFor) Gone(context.Context, string) <-chan struct{} { return a.gone }

// An agent whose token somebody's leaving ended is started again: its tasks
// wait for it. A removed member's cannot come back.
func TestAnEndedTokenSaysWhetherItsAgentComesBack(t *testing.T) {
	for member, want := range map[string]error{"": errTokenRetired, "bob": errAccessEnded} {
		a := endsFor{gone: make(chan struct{})}
		h := &Handler{Hub: NewHub(), Auth: a}
		c, err := h.Hub.admit(100, "user-1", "t", bridgeMeta{member: member})
		if err != nil {
			t.Fatal(err)
		}
		h.watch(c)
		close(a.gone)
		select {
		case <-c.Done():
		case <-time.After(5 * time.Second):
			t.Fatal("it stayed")
		}
		if !errors.Is(c.Err(), want) {
			t.Errorf("member %q ended with %v, want %v", member, c.Err(), want)
		}
	}

	shrink(t, &graceWindow, 200*time.Millisecond)
	rec := &recorder{}
	a := startAgent(t, rec)
	l := a.ready(rec, `{"sessionId":"s1"}`)
	l.DeliverTask(context.Background(), 42, "go")
	a.answer(a.expect("session/prompt"), `{"stopReason":"end_turn"}`)
	waitFor(t, func() bool { return l.(*link).e.busySession(42) == nil })
	ended := time.Now()
	l.(*link).e.c.End(errTokenRetired)
	rec.wait(t, func() bool { return len(rec.ended) == 1 })
	if waited := time.Since(ended); waited < 200*time.Millisecond {
		t.Errorf("settled after %v: the agent had no time to be back", waited)
	}
}
