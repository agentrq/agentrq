// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"context"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	"github.com/agentrq/agentrq/backend/internal/service/recovery/recoverytest"
)

// wantCut requires the task's turn to have ended as one cut off.
func wantCut(t *testing.T, rec *recorder, taskID int64) {
	t.Helper()
	rec.wait(t, func() bool { return rec.ends(taskID) > 0 })
	rec.read(func() {
		if rec.ends(taskID) != 1 || len(rec.log) == 0 || !strings.Contains(rec.log[0], noteConnectionLost) {
			t.Errorf("posted %q", rec.log)
		}
	})
}

// panics is a workspace whose method named in panics.
type panics struct {
	*recorder
	in string
}

func (p panics) boom(method string) {
	if p.in == method {
		panic("boom")
	}
}

func (p panics) RecordToolCall(ctx context.Context, taskID int64, c agentlink.ToolCall) int64 {
	p.boom("RecordToolCall")
	return p.recorder.RecordToolCall(ctx, taskID, c)
}

func (p panics) MarkTaskOngoing(ctx context.Context, linkID string, taskID int64) error {
	p.boom("MarkTaskOngoing")
	return p.recorder.MarkTaskOngoing(ctx, linkID, taskID)
}

func (p panics) PostAgentReply(ctx context.Context, linkID string, taskID int64, text string) (int64, error) {
	p.boom("PostAgentReply")
	return p.recorder.PostAgentReply(ctx, linkID, taskID, text)
}

func (p panics) AgentSession(ctx context.Context, taskID int64, agent string) (agentlink.Session, bool, error) {
	p.boom("AgentSession")
	return p.recorder.AgentSession(ctx, taskID, agent)
}

func startPanicking(t *testing.T, rec *recorder, in string) *agent {
	t.Helper()
	return startAgentWith(t, rec, agentOpts{deps: func(d *EngineDeps) {
		d.Workspace = func(int64, string) Workspace { return panics{rec, in} }
	}})
}

// wantEnded requires the server to have closed the connection.
func wantEnded(t *testing.T, a *agent) {
	t.Helper()
	a.closeCode() // fails unless a close frame arrives
}

// A request that panics is answered with an error, and the next one is
// served: nothing is left locked.
func TestAPanicInAnAgentsRequestFailsThatRequest(t *testing.T) {
	rec := &recorder{}
	a := startPanicking(t, rec, "RecordToolCall")
	l := a.ready(rec, `{"sessionId":"idle-1"}`)
	l.DeliverTask(context.Background(), 42, "[Task 42] go")
	p := a.expect("session/prompt")
	ask := func(id string) {
		a.write(`{"jsonrpc":"2.0","id":` + id + `,"method":"session/request_permission","params":{"sessionId":"idle-1","toolCall":{"toolCallId":"c` + id + `","title":"rm","kind":"execute"},"options":[{"optionId":"a","name":"Allow","kind":"allow_once"}]}}`)
		m := a.next()
		for m.Method != "" {
			m = a.next()
		}
		if m.Error == nil || m.Error.Message != recovery.ErrPanicked.Error() {
			t.Fatalf("answer = %+v", m)
		}
	}
	recoverytest.Want(t, "acp: an agent's request", func() { ask("901") })
	recoverytest.Want(t, "acp: an agent's request", func() { ask("902") })
	a.answer(p, `{"stopReason":"end_turn"}`)
}

// A connection whose updates can no longer be applied is ended: what the
// engine holds of it may be half changed.
func TestAPanicApplyingUpdatesEndsTheConnection(t *testing.T) {
	rec := &recorder{}
	a := startPanicking(t, rec, "RecordToolCall")
	l := a.ready(rec, `{"sessionId":"idle-1"}`)
	l.DeliverTask(context.Background(), 42, "[Task 42] go")
	a.expect("session/prompt")
	recoverytest.Want(t, "acp: applying updates", func() {
		a.update("idle-1", `{"sessionUpdate":"tool_call","toolCallId":"c1","title":"ls","kind":"execute","status":"in_progress"}`)
		wantEnded(t, a)
	})
}

func TestAPanicRunningATurnDoesNotFinishIt(t *testing.T) {
	rec := &recorder{}
	a := startPanicking(t, rec, "MarkTaskOngoing")
	l := a.ready(rec, `{"sessionId":"idle-1"}`)
	recoverytest.Want(t, "acp: running a turn", func() {
		l.DeliverTask(context.Background(), 42, "[Task 42] go")
		wantEnded(t, a)
	})
	// The turn ends as one cut off, never as one the agent answered.
	wantCut(t, rec, 42)
}

// A turn that panics before the connection's end can see it busy is still
// told of and ended, or its task would take no message.
func TestAPanicBeforeATurnHasASessionEndsItWithANote(t *testing.T) {
	rec := &recorder{}
	a := startPanicking(t, rec, "AgentSession")
	l := a.ready(rec, `{"sessionId":"idle-1"}`)
	recoverytest.Want(t, "acp: running a turn", func() {
		l.DeliverTask(context.Background(), 42, "[Task 42] go")
		wantEnded(t, a)
	})
	wantCut(t, rec, 42)
}

// A restart and a taken turn run on the same goroutine as a sent one.
func TestAPanicRestartingOrFinishingATakenTurnEndsTheConnection(t *testing.T) {
	ready := make(chan struct{})
	close(ready)
	for name, d := range map[string]delivery{
		"restart": {taskID: 1, restart: true},
		"taken":   {taskID: 1, taken: &takenTurn{ready: ready}}, // no session
	} {
		c := newConnection("c", 1, "u", bridgeMeta{})
		e := &engineV1{c: c, ctx: context.Background(), sessions: newSessionSet()} // no workspace to tell
		e.q = newTurnQueue(e.runTurn, func() {})
		e.sessions.add(&session{id: "s", taskID: 1})
		recoverytest.Want(t, "acp: running a turn", func() { e.runTurn(d) })
		if c.Err() != recovery.ErrPanicked {
			t.Errorf("%s: err = %v", name, c.Err())
		}
	}
}

// A connection whose reader, writer or state is left half done is ended.
func TestAPanicInAConnectionsOwnWorkEndsIt(t *testing.T) {
	for in, run := range map[string]func(c *connection){
		"acp: reading from an agent": func(c *connection) { c.reader(nil) },
		"acp: writing to an agent":   func(c *connection) { c.writer(nil, nil) },
	} {
		c := newConnection("c", 1, "u", bridgeMeta{})
		c.timing.ping = -1 // what the writer panics on
		recoverytest.Want(t, in, func() { run(c) })
		select {
		case <-c.Done():
		default:
			t.Errorf("%s: the connection goes on", in)
		}
		if c.Err() != recovery.ErrPanicked {
			t.Errorf("%s: err = %v", in, c.Err())
		}
	}
}

// A teardown that panics telling of a cut turn still lets go of the link: one
// left attached would be offered tasks no agent gets.
func TestAPanicTearingDownStillDetachesTheLink(t *testing.T) {
	rec := &recorder{}
	a := startPanicking(t, rec, "PostAgentReply")
	l := a.ready(rec, `{"sessionId":"idle-1"}`)
	l.DeliverTask(context.Background(), 42, "[Task 42] go")
	a.expect("session/prompt")
	recoverytest.Want(t, "acp: telling of cut turns", func() {
		a.control(`{"agentrqBridge":"bye"}`)
		rec.wait(t, func() bool { return len(rec.detached) == 1 })
	})
}
