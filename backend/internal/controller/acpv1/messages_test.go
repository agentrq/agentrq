// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
)

func hasMessages(rec *recorder, ids ...int64) func() bool {
	return func() bool { return slices.Equal(rec.has, ids) }
}

// The agent has a message once its turn is marked: cut then, it is carried on
// with the message. One queued behind it still waits.
func TestTheAgentHasAMessageAsItsTurnStarts(t *testing.T) {
	rec := &recorder{}
	a := startAgentWith(t, rec, agentOpts{newer: true})
	a.control(`{"agentrqBridge":"turn"}`)
	l := a.ready(rec, `{"sessionId":"idle-1"}`)
	l.DeliverTask(agentlink.WithMessages(context.Background(), 1), 42, "yes")
	// The person's own second "yes" is no repeat of the poller's.
	l.DeliverTask(agentlink.WithMessages(context.Background(), 2), 42, "yes")
	l.DeliverTask(context.Background(), 42, "yes")
	p := a.expect("session/prompt")
	rec.read(func() {
		if !hasMessages(rec, 1)() {
			t.Errorf("has %v as the first turn starts, want 1", rec.has)
		}
	})
	a.answer(p, `{"stopReason":"end_turn"}`)
	p = a.expect("session/prompt")
	rec.wait(t, hasMessages(rec, 1, 2))
	a.answer(p, `{"stopReason":"end_turn"}`)
	a.quiet()
}

// A turn that could not be marked is not carried on, so its message waits
// until it has ended, and still waits when the connection goes first.
func TestTheAgentHasAMessageAsAnUnmarkedTurnEnds(t *testing.T) {
	for name, cut := range map[string]bool{"ended": false, "cut": true} {
		t.Run(name, func(t *testing.T) {
			rec := &recorder{unmarked: true}
			a := startAgentWith(t, rec, agentOpts{newer: true})
			a.control(`{"agentrqBridge":"turn"}`)
			l := a.ready(rec, `{"sessionId":"idle-1"}`)
			l.DeliverTask(agentlink.WithMessages(context.Background(), 1), 42, "go")
			p := a.expect("session/prompt")
			rec.read(func() {
				if len(rec.has) != 0 || !slices.Equal(rec.shown, []int64{1}) {
					t.Errorf("has %v before the turn ended, and the page says %v", rec.has, rec.shown)
				}
			})
			if cut {
				a.control(`{"agentrqBridge":"exit","code":1}`)
				a.drop()
				rec.wait(t, func() bool { return len(rec.detached) == 1 })
				rec.read(func() {
					if len(rec.has) != 0 {
						t.Errorf("has %v though the connection went first", rec.has)
					}
				})
				return
			}
			a.answer(p, `{"stopReason":"end_turn"}`)
			rec.wait(t, hasMessages(rec, 1))
		})
	}
}

// A message whose turn was cancelled before it started never reached the agent:
// the task may have been handed to another.
func TestTheAgentHasNoMessageOfACancelledTurn(t *testing.T) {
	rec := &recorder{}
	a := startAgentWith(t, rec, agentOpts{newer: true})
	a.control(`{"agentrqBridge":"turn"}`)
	l := a.ready(rec, `{"sessionId":"idle-1"}`)
	l.DeliverTask(agentlink.WithMessages(context.Background(), 1), 42, "go")
	p := a.expect("session/prompt")
	l.DeliverTask(agentlink.WithMessages(context.Background(), 2), 42, "queued")
	if !l.CancelTask(context.Background(), 42) {
		t.Fatal("nothing to cancel")
	}
	a.answer(p, `{"stopReason":"cancelled"}`)
	l.DeliverTask(agentlink.WithMessages(context.Background(), 3), 42, "next")
	a.answer(a.expectPrompt("idle-1", "next"), `{"stopReason":"end_turn"}`)
	rec.wait(t, hasMessages(rec, 1, 3))
}

// What was written while a turn changed hands is the agent's as its own turn
// starts.
func TestTheAgentHasWhatWasWrittenMeanwhile(t *testing.T) {
	rec := running()
	rec.written = []agentlink.Message{{ID: 5, Text: "also this", At: turnStart.Add(time.Second)}}
	a, _ := takenOver(t, rec)
	a.caughtUp()
	a.ends(`{"stopReason":"end_turn"}`)
	a.expectPrompt("old-1", "[Reply to task "+b62(42)+"] also this")
	rec.wait(t, hasMessages(rec, 5))
}

// What was handed over as it was typed is prompted bare when it is a command,
// and as it was wrapped when it only looks like one.
func TestATypedCommandIsPromptedBare(t *testing.T) {
	rec := &recorder{}
	a := startAgent(t, rec)
	l := a.ready(rec, cursorSession("idle-1"))
	typed := func(text string) {
		l.DeliverTask(agentlink.WithTyped(context.Background(), text), 42, "[Reply to task] "+text)
	}
	typed("/etc/hosts is wrong")
	a.answer(a.expectPrompt("idle-1", "[Reply to task] /etc/hosts is wrong"), `{"stopReason":"end_turn"}`)
	typed("/mode plan")
	a.answer(a.expectParams("session/set_mode", `{"sessionId":"idle-1","modeId":"plan"}`), `{}`)
}
