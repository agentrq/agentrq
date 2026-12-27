// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	mock_auth "github.com/agentrq/agentrq/backend/internal/service/mocks/auth"
	"github.com/golang/mock/gomock"
)

// A native agent's tools connection introduces itself as it likes, and is
// known by the token its link presented: the next task it asks for is its
// link's agent's.
func TestANativeAgentsToolSessionAsksAsItsAgent(t *testing.T) {
	ps := NewWorkspaceServer(
		1, 0, "user", "http://localhost",
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		eventbus.New(), nil, nil, "icon", "name", "desc", nil, nil, nil, nil,
	)
	t.Cleanup(ps.Close)
	tokens := mock_auth.NewMockTokenService(gomock.NewController(t))
	tokens.EXPECT().ValidateToken(gomock.Any()).Return(nil, errNotTheRealThing).AnyTimes()
	ps.tokenSvc = tokens
	var asked [][]string
	ps.getNextTask = func(_ context.Context, names []string) (entity.Task, error) {
		asked = append(asked, names)
		return entity.Task{}, entity.ErrNotFound
	}
	ps.AttachAgentLink(&fakeLink{id: "acp1:a", token: "link-token"})
	ps.HandleAgentIdentity(context.Background(), "acp1:a", agentlink.IdentityReport{Agent: "cursor", Name: "Cursor Agent"})
	srv := httptest.NewServer(ps.Handler())
	t.Cleanup(srv.Close)

	ask := func(query, header string) []string {
		t.Helper()
		session := ""
		for _, body := range []string{
			`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"Cursor","version":"1"}}}`,
			`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
			`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"task","arguments":{"action":"get"}}}`,
		} {
			req, _ := http.NewRequest(http.MethodPost, srv.URL+query, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			req.Header.Set("MCP-Protocol-Version", "2025-06-18")
			if header != "" {
				req.Header.Set("Authorization", header)
			}
			if session != "" {
				req.Header.Set("Mcp-Session-Id", session)
			}
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = io.Copy(io.Discard, res.Body)
			_ = res.Body.Close()
			if session == "" {
				session = res.Header.Get("Mcp-Session-Id")
			}
		}
		if len(asked) == 0 {
			t.Fatal("no next task was asked for")
		}
		return asked[len(asked)-1]
	}

	for _, c := range []struct{ query, header string }{{"?token=link-token", ""}, {"", "Bearer link-token"}} {
		if got := ask(c.query, c.header); !slices.Equal(got, []string{"cursor", "Cursor Agent"}) {
			t.Errorf("%v: asked as %v", c, got)
		}
	}
	if got := ask("?token=another", ""); !slices.Equal(got, []string{"Cursor", "Cursor"}) {
		t.Errorf("another token's client asked as %v", got)
	}

	// Two agents' links with one token: which of them asks cannot be told.
	ps.AttachAgentLink(&fakeLink{id: "acp1:b", token: "link-token"})
	ps.HandleAgentIdentity(context.Background(), "acp1:b", agentlink.IdentityReport{Agent: "codex-acp", Name: "codex"})
	if got := ask("?token=link-token", ""); len(got) != 0 {
		t.Errorf("two agents on one token asked as %v", got)
	}
}
