// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/golang/mock/gomock"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	mock_auth "github.com/agentrq/agentrq/backend/internal/service/mocks/auth"
)

// Cursor, run natively, streams from the workspace's MCP server for its tools,
// as "Cursor", with its link's token. That stream is the link's agent, not a
// second one: counted, a new task was claimed for "Cursor", passed over by the
// link (`cursor`), and never reached the agent.
func TestALinksOwnToolStreamIsNotAnotherAgent(t *testing.T) {
	ctx := context.Background()
	replies := 0
	ps := permissionServer(t, &replies)
	ps.bus = eventbus.New()
	ps.agentIdentities = make(map[string]agentlink.ClientInfo)
	tokens := mock_auth.NewMockTokenService(gomock.NewController(t))
	tokens.EXPECT().ValidateToken(gomock.Any()).Return(nil, errNotTheRealThing).AnyTimes()
	ps.tokenSvc = tokens
	store := &fakeSessions{}
	namingTasks(ps, store, nil)
	ps.listTasks = func(context.Context, ListTasksFilter) ([]entity.Task, error) { return nil, nil }

	sessID := connectedServer(t, ps, "Cursor")
	streamFor(ps, sessID)
	ps.setStreamToken(sessID, "launch-token")
	cursor := &fakeLink{id: "acp1:a", token: "launch-token", free: 1}
	ps.AttachAgentLink(cursor)
	ps.HandleAgentIdentity(ctx, "acp1:a", agentlink.IdentityReport{Agent: "cursor", Name: "cursor"})

	if got := ps.Agents(); len(got) != 1 || got[0].Agent != "cursor" {
		t.Fatalf("Agents() = %+v, want the link alone", got)
	}
	ps.SendChannelNotification(ctx, 3, "task")
	if got, _, _ := cursor.recorded(); len(got) != 1 || got[0] != fmtTask(3, "task") {
		t.Errorf("cursor got %v, want task 3", got)
	}
	if store.named[3] != "" {
		t.Errorf("task 3 named %q, want unnamed: one agent is here", store.named[3])
	}

	// Gone, its link no longer vouches for the stream.
	ps.DetachAgentLink(ctx, "acp1:a")
	if got := ps.Agents(); len(got) != 1 || got[0].Agent != "Cursor" {
		t.Errorf("Agents() = %+v after the link left, want the MCP client", got)
	}
}

// A stream with a token of its own is an agent beside a link: Claude Code in a
// terminal gets its own launch token.
func TestAnotherTokensStreamIsAnAgent(t *testing.T) {
	replies := 0
	ps := permissionServer(t, &replies)
	ps.bus = eventbus.New()
	ps.agentIdentities = make(map[string]agentlink.ClientInfo)
	sessID := connectedServer(t, ps, "claude-code")
	streamFor(ps, sessID)
	ps.setStreamToken(sessID, "terminal-token")
	ps.AttachAgentLink(&fakeLink{id: "acp1:a", token: "launch-token"})
	ps.HandleAgentIdentity(context.Background(), "acp1:a", agentlink.IdentityReport{Agent: "cursor", Name: "cursor"})

	if got := ps.Agents(); len(got) != 2 || got[0].Agent != "claude-code" || got[1].Agent != "cursor" {
		t.Errorf("Agents() = %+v, want Claude Code and the link", got)
	}
	if ps.isLinkToken("") {
		t.Error("no token matched a link")
	}
}

// A session's token goes with its last stream.
func TestAStreamTokenGoesWithTheLastStream(t *testing.T) {
	ps := &WorkspaceServer{}
	ps.addStreamingSession("s")
	ps.addStreamingSession("s")
	ps.setStreamToken("s", "tok")
	ps.removeStreamingSession("s")
	if ps.streamTokens["s"] != "tok" {
		t.Error("token dropped while a stream is still open")
	}
	ps.removeStreamingSession("s")
	if _, ok := ps.streamTokens["s"]; ok {
		t.Error("token kept after the last stream closed")
	}
}

// The token is read as the MCP handler reads it: the parameter first, then a
// bearer header.
func TestBearerToken(t *testing.T) {
	for _, c := range []struct {
		name, url, auth, want string
	}{
		{"parameter", "/mcp/x?token=q", "Bearer h", "q"},
		{"header", "/mcp/x", "Bearer h", "h"},
		{"another scheme", "/mcp/x", "Basic h", ""},
		{"none", "/mcp/x", "", ""},
	} {
		r := httptest.NewRequest("GET", c.url, nil)
		if c.auth != "" {
			r.Header.Set("Authorization", c.auth)
		}
		if got := bearerToken(r); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
