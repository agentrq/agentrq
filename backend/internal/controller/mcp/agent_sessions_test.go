// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"testing"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
)

// fakeSessions is an AgentSessionStore over a map, failing saves with fail.
type fakeSessions struct {
	kept  map[int64]agentlink.Session
	fail  error
	asked string // the agent the last Get asked for
}

func (f *fakeSessions) Get(_ context.Context, taskID int64, agent string) (agentlink.Session, bool) {
	f.asked = agent
	k, ok := f.kept[taskID]
	return k, ok
}

func (f *fakeSessions) Save(_ context.Context, taskID int64, s agentlink.Session) error {
	if f.fail != nil {
		return f.fail
	}
	f.kept[taskID] = s
	return nil
}

func TestAgentSessions(t *testing.T) {
	ctx := context.Background()

	t.Run("with no store, nothing is kept and nothing is found", func(t *testing.T) {
		ps := &WorkspaceServer{}
		ps.SaveAgentSession(ctx, 1, agentlink.Session{SessionID: "s-1"})
		if _, ok := ps.AgentSession(ctx, 1, "claude-acp"); ok {
			t.Fatal("a server with no store found a session")
		}
	})

	t.Run("a session is kept in the store, and read back for its agent", func(t *testing.T) {
		store := &fakeSessions{kept: map[int64]agentlink.Session{}}
		ps := &WorkspaceServer{}
		ps.SetAgentSessions(store)
		want := agentlink.Session{Agent: "claude-acp", SessionID: "s-1", Model: "opus", Effort: "high"}
		ps.SaveAgentSession(ctx, 1, want)
		if got, ok := ps.AgentSession(ctx, 1, "claude-acp"); !ok || got != want || store.asked != "claude-acp" {
			t.Fatalf("AgentSession = %+v, %v for %q; want %+v for claude-acp", got, ok, store.asked, want)
		}
	})

	t.Run("a session the store cannot keep is only logged", func(t *testing.T) {
		store := &fakeSessions{kept: map[int64]agentlink.Session{}, fail: errors.New("database unavailable")}
		ps := &WorkspaceServer{}
		ps.SetAgentSessions(store)
		ps.SaveAgentSession(ctx, 1, agentlink.Session{SessionID: "s-1"})
		if len(store.kept) != 0 {
			t.Fatalf("kept %+v, want nothing", store.kept)
		}
	})
}

func TestAgentSessionStateIsPublished(t *testing.T) {
	ps, sub := newLinkServer(t)
	ps.HandleAgentSessionState(context.Background(), "acp1:A", 42, agentlink.SessionResuming)
	evt := readEvent(t, sub)
	if evt.Type != "agent.session" || evt.Payload["taskId"] != monoflake.ID(42).String() ||
		evt.Payload["workspaceId"] != monoflake.ID(100).String() || evt.Payload["state"] != "resuming" {
		t.Fatalf("published %+v, want task 42's session resuming", evt)
	}
}
