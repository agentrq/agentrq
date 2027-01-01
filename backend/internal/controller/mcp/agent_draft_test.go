// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
)

// draftEvent reads events until the next agent.draft one.
func draftEvent(t *testing.T, sub chan []byte) busEvent {
	t.Helper()
	for {
		if evt := readEvent(t, sub); evt.Type == "agent.draft" {
			return evt
		}
	}
}

func draftServer(t *testing.T) (*WorkspaceServer, chan []byte) {
	t.Helper()
	ps, sub := newLinkServer(t)
	ps.agentDrafts = map[int64]agentlink.DraftSnapshot{}
	return ps, sub
}

func TestStreamAgentDraft(t *testing.T) {
	ctx := context.Background()

	t.Run("publishes each frame camelCase with base62 ids, and keeps the draft so far", func(t *testing.T) {
		ps, sub := draftServer(t)
		ps.StreamAgentDraft(ctx, "acp1:a", 42, agentlink.Draft{Turn: 7, Text: "Hello", Full: true, Thought: "Reading."})
		evt := draftEvent(t, sub)
		want := map[string]any{"taskId": monoflake.ID(42).String(), "workspaceId": monoflake.ID(100).String(),
			"turn": float64(7), "offset": float64(0), "text": "Hello", "full": true, "thought": "Reading."}
		for k, v := range want {
			if evt.Payload[k] != v {
				t.Fatalf("payload %s = %v, want %v (payload %+v)", k, evt.Payload[k], v, evt.Payload)
			}
		}
		ps.StreamAgentDraft(ctx, "acp1:a", 42, agentlink.Draft{Turn: 7, Offset: 5, Text: " world", Thought: "Writing."})
		if evt := draftEvent(t, sub); evt.Payload["offset"] != float64(5) || evt.Payload["full"] != false {
			t.Fatalf("delta payload = %+v", evt.Payload)
		}
		if got := ps.AgentDraft(42); got == nil || *got != (agentlink.DraftSnapshot{Turn: 7, Text: "Hello world", Thought: "Writing."}) {
			t.Fatalf("draft = %+v, want the whole answer so far", got)
		}
	})

	t.Run("a frame that does not follow the draft leaves its text, and the next whole one replaces it", func(t *testing.T) {
		ps, sub := draftServer(t)
		ps.StreamAgentDraft(ctx, "acp1:a", 42, agentlink.Draft{Turn: 7, Text: "Hello", Full: true})
		ps.StreamAgentDraft(ctx, "acp1:a", 42, agentlink.Draft{Turn: 7, Offset: 9, Text: "lost", Thought: "Still."})
		if got := ps.AgentDraft(42); got.Text != "Hello" || got.Thought != "Still." {
			t.Fatalf("draft = %+v, want the text kept and the reasoning line moved on", got)
		}
		ps.StreamAgentDraft(ctx, "acp1:a", 42, agentlink.Draft{Turn: 8, Offset: 5, Text: "other turn"})
		if got := ps.AgentDraft(42); got.Turn != 7 || got.Text != "Hello" {
			t.Fatalf("draft = %+v, want another turn's delta ignored", got)
		}
		ps.StreamAgentDraft(ctx, "acp1:a", 42, agentlink.Draft{Turn: 8, Text: "Fresh", Full: true})
		if got := ps.AgentDraft(42); got.Turn != 8 || got.Text != "Fresh" {
			t.Fatalf("draft = %+v, want the whole frame's", got)
		}
		ps.StreamAgentDraft(ctx, "acp1:a", 43, agentlink.Draft{Turn: 9, Offset: 3, Text: "mid"})
		if got := ps.AgentDraft(43); got != nil {
			t.Fatalf("draft = %+v, want none from a delta with nothing before it", got)
		}
		for range 5 {
			draftEvent(t, sub) // every frame still reaches the pages, which check it themselves
		}
	})
}

func TestAgentDraftEndsWithTheFooter(t *testing.T) {
	ctx := context.Background()
	rec := newTelemetryRecorder(t)
	bus := eventbus.New()
	sub := bus.Subscribe(100, rec.ps.userID, rec.ps.userID)
	t.Cleanup(func() { bus.Unsubscribe(100, rec.ps.userID, sub) })
	rec.ps.bus, rec.ps.agentDrafts = bus, map[int64]agentlink.DraftSnapshot{}

	// The native engine's footer always names its task.
	footer := usageText("")
	footer.TaskID = monoflake.ID(42).String()
	rec.ps.StreamAgentDraft(ctx, "acp1:a", 42, agentlink.Draft{Turn: 7, Text: "Hello", Full: true})
	draftEvent(t, sub)
	rec.ps.HandleAgentTelemetry(ctx, "sess-1", footer)
	if evt := draftEvent(t, sub); evt.Payload["done"] != true || evt.Payload["taskId"] != monoflake.ID(42).String() {
		t.Fatalf("payload = %+v, want the draft done", evt.Payload)
	}
	if got := rec.ps.AgentDraft(42); got != nil {
		t.Fatalf("draft = %+v after the footer, want none", got)
	}
	rec.ps.HandleAgentTelemetry(ctx, "sess-1", footer)
	expectNoEvent(t, sub) // no draft, nothing to end

	// A task deleted mid-turn: its footer finds no task to revise, and still
	// frees its own draft, never another task's.
	rec.ps.StreamAgentDraft(ctx, "acp1:a", 42, agentlink.Draft{Turn: 8, Text: "Other", Full: true})
	rec.ps.StreamAgentDraft(ctx, "acp1:a", 77, agentlink.Draft{Turn: 9, Text: "Gone", Full: true})
	gone := footer
	gone.SessionID, gone.TaskID = "sess-unknown", monoflake.ID(77).String()
	rec.ps.HandleAgentTelemetry(ctx, "sess-unknown", gone)
	if rec.ps.AgentDraft(77) != nil || rec.ps.AgentDraft(42) == nil {
		t.Fatalf("drafts 77=%+v 42=%+v, want only the deleted task's dropped", rec.ps.AgentDraft(77), rec.ps.AgentDraft(42))
	}
}

func TestStreamAgentDraftArchived(t *testing.T) {
	ps, sub := draftServer(t)
	now := time.Now()
	ps.archivedAt = &now
	ps.StreamAgentDraft(context.Background(), "acp1:a", 42, agentlink.Draft{Turn: 7, Text: "Hello", Full: true})
	if got := ps.AgentDraft(42); got != nil {
		t.Fatalf("draft = %+v in an archived workspace, want none", got)
	}
	expectNoEvent(t, sub)
}

func TestManager_AgentDraft(t *testing.T) {
	m := NewManager(func(workspaceID int64, userID string) *WorkspaceServer {
		return &WorkspaceServer{workspaceID: workspaceID, userID: userID, bus: eventbus.New(),
			agentDrafts: map[int64]agentlink.DraftSnapshot{}}
	})
	if got := m.AgentDraft(1, 42); got != nil {
		t.Fatalf("draft = %+v with no server, want none", got)
	}
	m.Get(1, "user1").StreamAgentDraft(context.Background(), "acp1:a", 42, agentlink.Draft{Turn: 7, Text: "Hi", Full: true})
	if got := m.AgentDraft(1, 42); got == nil || got.Text != "Hi" {
		t.Fatalf("draft = %+v, want the server's", got)
	}
}
