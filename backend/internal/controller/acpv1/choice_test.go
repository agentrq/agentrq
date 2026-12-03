// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"context"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
)

// A task created with a model and level for the agent runs its first session
// on them, and nothing else moves: not the engine's defaults, not the other
// sessions.
func TestTaskChoice(t *testing.T) {
	chose := func(agent, model, effort string) chosenFor {
		return chosenFor{agent: agent, choice: agentlink.Choice{Model: model, Effort: effort}}
	}

	t.Run("the idle session a task adopts is put on its choice", func(t *testing.T) {
		rec := &recorder{chosen: map[int64]chosenFor{42: chose("example-agent", "model-small", "low")}}
		a := startAgent(t, rec)
		l := a.readyAsking(rec)
		l.DeliverTask(context.Background(), 42, "go")
		a.answer(a.expectParams("session/set_config_option", `{"sessionId":"sess-1","configId":"model","value":"model-small"}`), `{}`)
		a.answer(a.expectParams("session/set_config_option", `{"sessionId":"sess-1","configId":"effort","value":"low"}`), `{}`)
		a.answer(a.expectParams("session/prompt", `{"sessionId":"sess-1","prompt":[{"type":"text","text":"go"}]}`), `{"stopReason":"end_turn"}`)
		rec.wait(t, func() bool { return rec.ends(42) == 1 })
		e := l.(*link).e
		e.mu.Lock()
		s := e.sessions.byTask[42]
		preferredModel, preferredEffort, current, effort, pickModel, pickEffort := e.preferredModel, e.preferredEffort, s.current, s.effort, s.pickModel, s.pickEffort
		e.mu.Unlock()
		if current != "model-small" || effort != "low" || pickModel != "model-small" || pickEffort != "low" {
			t.Fatalf("the session is on %q/%q picked %q/%q, want model-small/low", current, effort, pickModel, pickEffort)
		}
		if preferredModel != "" || preferredEffort != "" {
			t.Fatalf("the engine now prefers %q/%q, want its defaults untouched", preferredModel, preferredEffort)
		}
		rec.read(func() {
			if last := rec.kept[42]; last.Model != "model-small" || last.Effort != "low" {
				t.Fatalf("kept %+v, want the task's session on model-small/low", last)
			}
		})
	})

	t.Run("an idle session adopted with a choice of no model is only reported", func(t *testing.T) {
		rec := &recorder{chosen: map[int64]chosenFor{42: chose("example-agent", "", "")}}
		a := startAgent(t, rec)
		l := a.readyAsking(rec)
		rec.wait(t, func() bool { return len(rec.models) == 1 })
		a.turn(rec, l, 42, "sess-1", "end_turn")
		rec.read(func() {
			if m := rec.models[len(rec.models)-1]; m.TaskID != b62(42) || m.CurrentModel != "model-large" {
				t.Fatalf("models last reported %+v, want task 42's on model-large", m)
			}
		})
		a.quiet()
	})

	t.Run("a new session goes on the task's choice, the next one on the defaults again", func(t *testing.T) {
		rec := &recorder{chosen: map[int64]chosenFor{43: chose("example-agent", "model-small", "low")}}
		a := startAgent(t, rec)
		l := a.readyAsking(rec)
		a.turn(rec, l, 42, "sess-1", "end_turn")
		l.DeliverTask(context.Background(), 43, "next")
		a.answer(a.expect("session/new"), strings.Replace(string(fixture(t, "session_new.response.json")), "sess-1", "sess-2", 1))
		a.answer(a.expectParams("session/set_config_option", `{"sessionId":"sess-2","configId":"model","value":"model-small"}`), `{}`)
		a.answer(a.expectParams("session/set_config_option", `{"sessionId":"sess-2","configId":"effort","value":"low"}`), `{}`)
		a.answer(a.expectParams("session/set_mode", `{"sessionId":"sess-2","modeId":"read-only"}`), `{}`)
		a.answer(a.expectParams("session/prompt", `{"sessionId":"sess-2","prompt":[{"type":"text","text":"next"}]}`), `{"stopReason":"end_turn"}`)
		rec.wait(t, func() bool { return rec.ends(43) == 1 })
		l.DeliverTask(context.Background(), 44, "last")
		a.answer(a.expect("session/new"), strings.Replace(string(fixture(t, "session_new.response.json")), "sess-1", "sess-3", 1))
		a.answer(a.expectParams("session/set_mode", `{"sessionId":"sess-3","modeId":"read-only"}`), `{}`)
		a.answer(a.expectParams("session/prompt", `{"sessionId":"sess-3","prompt":[{"type":"text","text":"last"}]}`), `{"stopReason":"end_turn"}`)
		rec.wait(t, func() bool { return rec.ends(44) == 1 })
		e := l.(*link).e
		e.mu.Lock()
		first := e.sessions.byTask[42].current
		e.mu.Unlock()
		if first != "model-large" {
			t.Fatalf("task 42's session moved to %q, want it on model-large still", first)
		}
	})

	t.Run("another agent's choice is ignored", func(t *testing.T) {
		rec := &recorder{chosen: map[int64]chosenFor{42: chose("other-agent", "model-small", "low")}}
		a := startAgent(t, rec)
		l := a.readyAsking(rec)
		a.turn(rec, l, 42, "sess-1", "end_turn")
		a.quiet()
	})

	t.Run("a task that lost its session is not put back on its choice", func(t *testing.T) {
		rec := &recorder{kept: keptFor(42, agentlink.Session{Agent: "example-agent", SessionID: "old-1"}),
			chosen: map[int64]chosenFor{42: chose("example-agent", "model-small", "low")}}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		l.DeliverTask(context.Background(), 42, "go")
		a.fail(a.expect("session/resume"), codeNotFound, "session not found")
		a.answer(a.expectParams("session/prompt", `{"sessionId":"idle-1","prompt":[{"type":"text","text":"go"}]}`), `{"stopReason":"end_turn"}`)
		rec.wait(t, func() bool { return rec.ends(42) == 1 })
		rec.read(func() {
			if rec.choiceReads != 0 {
				t.Fatalf("the choice was read %d times, want never for a task that had a session", rec.choiceReads)
			}
		})
	})
}
