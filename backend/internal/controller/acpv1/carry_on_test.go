// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
)

func TestCarryOn(t *testing.T) {
	t.Run("a turn is marked started before its prompt and ended with it", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		a.turn(rec, l, 42, "idle-1", "end_turn", func() {
			rec.read(func() {
				if !slices.Equal(rec.turnMarks, []string{"42|true"}) {
					t.Errorf("marks during the turn were %q, want it started", rec.turnMarks)
				}
			})
		})
		rec.read(func() {
			if !slices.Equal(rec.turnMarks, []string{"42|true", "42|false"}) {
				t.Fatalf("marks were %q, want started, then ended", rec.turnMarks)
			}
		})
	})

	t.Run("a turn the agent's exit cuts off stays marked", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		l.DeliverTask(context.Background(), 42, "go")
		a.expect("session/prompt")
		a.control(`{"agentrqBridge":"exit","code":1}`)
		rec.wait(t, func() bool { return len(rec.detached) == 1 })
		rec.read(func() {
			if !slices.Equal(rec.turnMarks, []string{"42|true"}) {
				t.Fatalf("marks were %q, want it left started", rec.turnMarks)
			}
		})
	})

	t.Run("a new connection carries the cut turns on, in the restored session, with nothing in the chat", func(t *testing.T) {
		rec := &recorder{cut: []int64{42}, kept: keptFor(42, agentlink.Session{Agent: "example-agent", SessionID: "old-1"})}
		a := startAgent(t, rec)
		a.answer(a.expect("initialize"), string(fixture(t, "initialize.response.json")))
		a.answer(a.expect("session/new"), `{"sessionId":"idle-1"}`)
		a.answer(a.expectParams("session/resume", `{"sessionId":"old-1","mcpServers":`+workspaceServers+`}`), `{}`)
		want := fmt.Sprintf(carryOnPrompt, b62(42))
		p := a.expectParams("session/prompt", `{"sessionId":"old-1","prompt":[{"type":"text","text":"`+want+`"}]}`)
		a.chunk("old-1", "agent_message_chunk", "Back on it.")
		a.answer(p, `{"stopReason":"end_turn"}`)
		rec.wait(t, func() bool { return rec.ends(42) == 1 })
		rec.read(func() {
			if rec.cutAsked != "example-agent" || !slices.Equal(rec.log, []string{"reply:Back on it.", "usage:"}) {
				t.Fatalf("asked about %q and the human read %q, want example-agent's cut turns and only the agent's answer", rec.cutAsked, rec.log)
			}
			// No message starts it, so the composer knows of it only by this.
			if len(rec.turnStarts) != 1 || rec.turnStarts[0].TaskID != b62(42) {
				t.Fatalf("turn starts were %+v, want the carrying on's", rec.turnStarts)
			}
		})
		// Tried once: the mark goes before the carrying on, which sets none, so
		// a carrying on cut off again is not handed back on the next connect.
		rec.read(func() {
			if !slices.Equal(rec.turnMarks, []string{"42|false", "42|false"}) {
				t.Fatalf("marks were %q, want cleared, and never set by the carrying on", rec.turnMarks)
			}
		})
	})

	t.Run("an agent that cannot take a session up again marks no turns and carries nothing on", func(t *testing.T) {
		rec := &recorder{cut: []int64{42}}
		a := startAgent(t, rec)
		l := a.readyWith(rec, `{"protocolVersion":1,"agentInfo":{"name":"example-agent"}}`, `{"sessionId":"idle-1"}`)
		a.turn(rec, l, 7, "idle-1", "end_turn")
		rec.read(func() {
			if rec.cutAsked != "" || len(rec.turnMarks) != 0 {
				t.Fatalf("asked about %q and marked %q, want neither", rec.cutAsked, rec.turnMarks)
			}
		})
	})
}

func TestCarryOnWithoutItsSession(t *testing.T) {
	t.Run("a cut turn whose session cannot be taken up again is left to the person", func(t *testing.T) {
		var n restoreCounts
		rec := &recorder{cut: []int64{42}, kept: keptFor(42, agentlink.Session{Agent: "example-agent", SessionID: "old-1"})}
		a := startAgentWith(t, rec, withRestoreCounts(rec, &n))
		a.answer(a.expect("initialize"), string(fixture(t, "initialize.response.json")))
		a.answer(a.expect("session/new"), `{"sessionId":"idle-1"}`)
		a.fail(a.expect("session/resume"), codeNotFound, "session not found")
		rec.wait(t, func() bool { return rec.ends(42) == 1 })
		a.quiet() // no prompt, in the idle session or a new one
		rec.read(func() {
			if !slices.Equal(rec.log, []string{"usage:"}) {
				t.Fatalf("the human read %q, want only the footer", rec.log)
			}
			if n.failed != 1 || rec.kept[42].SessionID != "old-1" {
				t.Fatalf("failed %d, kept %+v; want the failure counted and old-1 still kept", n.failed, rec.kept[42])
			}
		})
	})

	t.Run("a cut turn with no session of this agent's to take up is left to the person", func(t *testing.T) {
		rec := &recorder{cut: []int64{42}}
		a := startAgent(t, rec)
		a.answer(a.expect("initialize"), string(fixture(t, "initialize.response.json")))
		a.answer(a.expect("session/new"), `{"sessionId":"idle-1"}`)
		rec.wait(t, func() bool { return rec.ends(42) == 1 })
		a.quiet()
		rec.read(func() {
			if !slices.Equal(rec.log, []string{"usage:"}) {
				t.Fatalf("the human read %q, want only the footer", rec.log)
			}
		})
	})
}
