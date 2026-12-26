// Copyright 2026 Contextual, Inc. https://agentrq.com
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

func (p panics) AgentChoice(ctx context.Context, taskID int64, names ...string) (agentlink.Choice, bool) {
	p.boom("AgentChoice")
	return p.recorder.AgentChoice(ctx, taskID, names...)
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
	rec.wait(t, func() bool { return rec.ends(42) > 0 })
	rec.read(func() {
		if len(rec.log) == 0 || !strings.Contains(rec.log[0], noteConnectionLost) {
			t.Errorf("posted %q", rec.log)
		}
	})
}

func TestAPanicOpeningASessionIsAnswered(t *testing.T) {
	rec := &recorder{}
	a := startPanicking(t, rec, "AgentChoice")
	a.answer(a.expect("initialize"), string(fixture(t, "initialize.response.json")))
	a.answer(a.expect("session/new"), `{"sessionId":"idle-1"}`)
	l := rec.link(t)
	got := recoverytest.Run(t, func() {
		l.DeliverTask(context.Background(), 42, "[Task 42] go")
		wantEnded(t, a)
	})
	if !strings.HasPrefix(got, "acp: ") {
		t.Errorf("recovered in %q", got)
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
