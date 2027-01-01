// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	mcpctrl "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/mustafaturan/monoflake"
)

// streamWorkspace is the workspace every request in this file is addressed to.
const streamWorkspace = int64(12345)

var streamWorkspaceID = monoflake.ID(streamWorkspace).String()

// streamUser owns streamWorkspace.
var streamUser = monoflake.ID(777).String()

// streamTokens signs for real, so a workspace token is judged by its audience
// exactly as it is in production.
var streamTokens = auth.NewTokenService(auth.TokenConfig{APISecret: "streamable-test-secret", MCPSecret: "streamable-test-secret"})

func mintWorkspaceToken(t *testing.T, workspaceID, tokenType string) string {
	t.Helper()
	tok, err := streamTokens.CreateMCPToken(streamUser, "", workspaceID, tokenType)
	if err != nil {
		t.Fatalf("minting a %s token: %v", tokenType, err)
	}
	return tok
}

// accessCrud answers the workspace access check the way it is told to.
type accessCrud struct {
	mockCrud
	allowed bool
	err     error
}

func (c *accessCrud) CheckWorkspaceAccess(ctx context.Context, id int64, userID string) (bool, error) {
	return c.allowed, c.err
}

// streamRouter mounts the handler over a real workspace server, and reports how
// many times that server looked for the task a permission request belongs to —
// which is what a relayed channel notification does first.
func streamRouter(t *testing.T, tokens auth.TokenService, crud *accessCrud) (*http.ServeMux, *atomic.Int32) {
	t.Helper()
	var lookups atomic.Int32
	listTasks := func(context.Context, mcpctrl.ListTasksFilter) ([]entity.Task, error) {
		lookups.Add(1)
		return nil, nil
	}
	manager := mcpctrl.NewManager(func(workspaceID int64, userID string) *mcpctrl.WorkspaceServer {
		return mcpctrl.NewWorkspaceServer(
			workspaceID, 0, userID, "http://localhost",
			nil, nil, nil, nil, listTasks, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
			eventbus.New(), nil, nil, "icon", "name", "desc", nil, nil, nil, nil,
		)
	})
	t.Cleanup(func() { manager.Remove(streamWorkspace) })

	mux := http.NewServeMux()
	New(Params{
		MCPManager: manager,
		TokenSvc:   tokens,
		Crud:       crud,
		CIMD:       &fakeCIMD{},
		BaseURL:    "https://agentrq.com",
		Mux:        mux,
	})
	return mux, &lookups
}

const initializeBody = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"0"}}}`

func streamRequest(method, target, body string) *http.Request {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	return req
}

// A preflight is answered by the CORS wrapper itself and never reaches the
// endpoint, which would refuse it for carrying no token.
func TestStreamable_PreflightIsAnsweredByTheCORSWrapper(t *testing.T) {
	mux, _ := streamRouter(t, streamTokens, &accessCrud{allowed: true})

	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodOptions, "/mcp/workspace", nil))

	if w.Code != http.StatusOK {
		t.Fatalf("preflight answered %d, want 200", w.Code)
	}
	if got := w.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("Access-Control-Allow-Origin = %q, want *", got)
	}
	if w.Body.Len() != 0 {
		t.Errorf("preflight carried a body: %q", w.Body.String())
	}
}

// Only an access token opens a workspace: a refresh token and one that does not
// verify are challenged, wherever the token is carried.
func TestStreamable_ChallengesAnythingButAnAccessToken(t *testing.T) {
	mux, _ := streamRouter(t, streamTokens, &accessCrud{allowed: true})

	cases := []struct {
		name  string
		token string
	}{
		{"a refresh token", mintWorkspaceToken(t, streamWorkspaceID, "refresh")},
		{"a token that does not verify", "not-a-token"},
	}
	for _, tc := range cases {
		for _, carrier := range []string{"query", "header"} {
			t.Run(tc.name+" in the "+carrier, func(t *testing.T) {
				target := "/mcp/workspace"
				if carrier == "query" {
					target += "?token=" + tc.token
				}
				req := streamRequest(http.MethodPost, target, initializeBody)
				if carrier == "header" {
					req.Header.Set("Authorization", "Bearer "+tc.token)
				}

				w := httptest.NewRecorder()
				mux.ServeHTTP(w, req)

				if w.Code != http.StatusUnauthorized {
					t.Fatalf("answered %d, want 401", w.Code)
				}
				if !strings.Contains(w.Body.String(), "situational security: unauthorized") {
					t.Errorf("body %q does not say unauthorized", w.Body.String())
				}
				if !strings.Contains(w.Header().Get("WWW-Authenticate"), "resource_metadata=") {
					t.Errorf("challenge %q names no resource metadata", w.Header().Get("WWW-Authenticate"))
				}
			})
		}
	}
}

// The workspace's own access token reaches its MCP server, which opens a
// session for it.
func TestStreamable_AWorkspaceTokenReachesItsServer(t *testing.T) {
	mux, _ := streamRouter(t, streamTokens, &accessCrud{allowed: true})
	req := streamRequest(http.MethodPost, "/mcp/workspace", initializeBody)
	req.Header.Set("Authorization", "Bearer "+mintWorkspaceToken(t, streamWorkspaceID, "access"))

	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("initialize answered %d: %s", w.Code, w.Body.String())
	}
	if w.Header().Get("Mcp-Session-Id") == "" {
		t.Error("initialize opened no session")
	}
	if !strings.Contains(w.Body.String(), `"serverInfo"`) {
		t.Errorf("initialize answered %q, want the server's info", w.Body.String())
	}
}

// A channel notification the SDK would refuse is handed to the workspace
// server directly and answered with an empty 200.
func TestStreamable_ACustomChannelNotificationIsHandedToTheServer(t *testing.T) {
	mux, lookups := streamRouter(t, streamTokens, &accessCrud{allowed: true})
	token := mintWorkspaceToken(t, streamWorkspaceID, "access")
	session := serveStatic(mux, "http://localhost/mcp/workspace", token, initializeBody).Header().Get("Mcp-Session-Id")
	w := askOn(mux, token, session)

	if w.Code != http.StatusOK {
		t.Fatalf("notification answered %d: %s", w.Code, w.Body.String())
	}
	if w.Body.Len() != 0 {
		t.Errorf("notification answered with a body: %q", w.Body.String())
	}
	if got := w.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", got)
	}
	if lookups.Load() == 0 {
		t.Error("the workspace server never looked for the request's task; the notification did not reach it")
	}
}

func askOn(mux http.Handler, token, session string) *httptest.ResponseRecorder {
	req := streamRequest(http.MethodPost, "/mcp/workspace", `{"jsonrpc":"2.0","method":"notifications/claude/channel/permission_request","params":{"request_id":"r1","tool_name":"Bash"}}`)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Mcp-Session-Id", session)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	return w
}

// A permission request on a session that is no longer held is asked, and its
// agent is told 404, so that it starts a new session and hears the answer.
func TestStreamable_APermissionRequestOnAClosedSessionIsAskedAndTold404(t *testing.T) {
	mux, lookups := streamRouter(t, streamTokens, &accessCrud{allowed: true})
	w := askOn(mux, mintWorkspaceToken(t, streamWorkspaceID, "access"), "session-1")
	if w.Code != http.StatusNotFound {
		t.Errorf("answered %d %s, want 404", w.Code, w.Body)
	}
	if lookups.Load() == 0 {
		t.Error("the request did not reach the workspace server")
	}
}
