// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

// staticMCPPost sends one message to url on a's server, returning the status,
// the session it opened and the body.
func staticMCPPost(a *App, url, token, session, body string) (int, string, string) {
	req := httptest.NewRequest(http.MethodPost, url, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", "2025-06-18")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if session != "" {
		req.Header.Set("Mcp-Session-Id", session)
	}
	rec := httptest.NewRecorder()
	a.server.(http.Handler).ServeHTTP(rec, req)
	return rec.Code, rec.Header().Get("Mcp-Session-Id"), rec.Body.String()
}

// Two workspaces share one URL: each token opens its own workspace, sees only
// its tasks, and cannot use the other's session. The same on the mcp. host,
// where CoreMCP takes every other path, as on a local server.
func TestStaticMCPURLServesTheTokensWorkspace(t *testing.T) {
	a := newTestApp(t, func(cfg *Config) { cfg.App.Domain = "example.com" })
	repo := base.New(a.db)
	ctx := context.Background()
	const user, wsA, wsB, taskA, taskB = int64(4_300_001), int64(4_300_002), int64(4_300_003), int64(4_300_004), int64(4_300_005)
	if _, err := repo.CreateUser(ctx, model.User{ID: user, Email: "static@example.com", Name: "Static"}); err != nil {
		t.Fatal(err)
	}
	tokens := auth.NewTokenService(auth.TokenConfig{APISecret: "acp-test-secret", MCPSecret: "acp-test-secret"})
	userID := monoflake.ID(user).String()
	mint := func(token string, err error) string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	for ws, task := range map[int64]int64{wsA: taskA, wsB: taskB} {
		if _, err := repo.CreateWorkspace(ctx, model.Workspace{ID: ws, UserID: user, Name: fmt.Sprint("Workspace ", ws)}); err != nil {
			t.Fatal(err)
		}
		if _, err := repo.CreateTask(ctx, model.Task{ID: task, WorkspaceID: ws, UserID: user, CreatedBy: "human", Assignee: "agent", Status: "notstarted", Title: "T", Body: fmt.Sprint("body of ", task)}); err != nil {
			t.Fatal(err)
		}
	}
	tokenA := mint(tokens.CreateMCPToken(userID, monoflake.ID(wsA).String(), "access"))
	tokenB := mint(tokens.CreateMCPToken(userID, monoflake.ID(wsB).String(), "access"))
	supervisor := mint(tokens.CreateSupervisorToken(userID, auth.SupervisorResource, "access"))

	open := func(url, token string) string {
		t.Helper()
		status, session, body := staticMCPPost(a, url, token, "", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`)
		if status != http.StatusOK || session == "" {
			t.Fatalf("%s: initialize = %d, session %q: %s", url, status, session, body)
		}
		if status, _, body := staticMCPPost(a, url, token, session, `{"jsonrpc":"2.0","method":"notifications/initialized"}`); status != http.StatusAccepted {
			t.Fatalf("%s: initialized = %d: %s", url, status, body)
		}
		return session
	}
	getTask := func(url, token, session string, task int64) string {
		t.Helper()
		args, _ := json.Marshal(map[string]any{"action": "get", "payload": map[string]any{"taskId": monoflake.ID(task).String()}})
		status, _, body := staticMCPPost(a, url, token, session, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"task","arguments":`+string(args)+`}}`)
		if status != http.StatusOK {
			t.Fatalf("%s: task get = %d: %s", url, status, body)
		}
		return body
	}

	for _, url := range []string{"http://mcp.example.com/mcp/workspace", "http://mcp.example.com/mcp/workspace/", "http://localhost/mcp/workspace", "http://localhost/mcp/workspace/"} {
		t.Run(url, func(t *testing.T) {
			sessionA, sessionB := open(url, tokenA), open(url, tokenB)
			for _, c := range []struct {
				token, session string
				own, other     int64
			}{{tokenA, sessionA, taskA, taskB}, {tokenB, sessionB, taskB, taskA}} {
				if body := getTask(url, c.token, c.session, c.own); !strings.Contains(body, fmt.Sprint("body of ", c.own)) {
					t.Errorf("its own task = %s", body)
				}
				if body := getTask(url, c.token, c.session, c.other); strings.Contains(body, fmt.Sprint("body of ", c.other)) {
					t.Errorf("it read the other workspace's task: %s", body)
				}
			}
			ping := `{"jsonrpc":"2.0","id":3,"method":"ping"}`
			if status, _, _ := staticMCPPost(a, url, tokenB, sessionA, ping); status != http.StatusNotFound {
				t.Errorf("A's session with B's token = %d, want 404", status)
			}
			if status, _, _ := staticMCPPost(a, url, tokenA, sessionA, ping); status != http.StatusOK {
				t.Errorf("A's session with its own token = %d, want 200", status)
			}
			if status, _, body := staticMCPPost(a, url, supervisor, "", ping); status != http.StatusForbidden || !strings.Contains(body, "use /mcp, not /mcp/workspace") {
				t.Errorf("a supervisor token = %d %s", status, body)
			}
		})
	}
	// The supervisor still answers the rest of its host.
	if status, _, body := staticMCPPost(a, "http://mcp.example.com/mcp", tokenA, "", `{"jsonrpc":"2.0","id":4,"method":"ping"}`); status != http.StatusUnauthorized {
		t.Errorf("a workspace token at /mcp = %d %s", status, body)
	}
}
