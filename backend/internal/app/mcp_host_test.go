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
	"github.com/agentrq/agentrq/backend/internal/service/config"
)

// mcpHostGet sends a GET for url to a's server, with extra headers.
func mcpHostGet(a *App, url string, header ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, url, nil)
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	a.server.(http.Handler).ServeHTTP(rec, req)
	return rec
}

// mcpHostApp is a server at https://agentrq.example.com with mcp.host set,
// one workspace, and tokens for it and for the supervisor.
func mcpHostApp(t *testing.T, mcpHost string) (a *App, workspace int64, wsToken, supervisor, session string) {
	t.Helper()
	a = newTestApp(t, func(cfg *Config) {
		cfg.App.Domain = "example.com"
		cfg.App.BaseURL = "https://agentrq.example.com"
		cfg.MCP.Host = mcpHost
	})
	repo := base.New(a.db)
	ctx := context.Background()
	const user, ws = int64(4_320_001), int64(4_320_002)
	if _, err := repo.CreateUser(ctx, model.User{ID: user, Email: "onehost@example.com", Name: "One host"}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CreateWorkspace(ctx, model.Workspace{ID: ws, UserID: user, Name: "One host"}); err != nil {
		t.Fatal(err)
	}
	tokens := auth.NewTokenService(auth.TokenConfig{APISecret: "acp-test-secret", MCPSecret: "acp-test-secret"})
	userID := monoflake.ID(user).String()
	var err error
	if wsToken, err = tokens.CreateMCPToken(userID, monoflake.ID(ws).String(), "access"); err != nil {
		t.Fatal(err)
	}
	if supervisor, err = tokens.CreateSupervisorToken(userID, auth.SupervisorResource, "access"); err != nil {
		t.Fatal(err)
	}
	return a, ws, wsToken, supervisor, newTestToken(t, tokens, userID)
}

const mcpHostInitialize = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`

// mcpHostOpen initializes MCP at url, and fails the test unless it answers:
// with a session, which the workspace server opens and the stateless
// supervisor doesn't.
func mcpHostOpen(t *testing.T, a *App, url, token string, stateful bool) string {
	t.Helper()
	status, session, body := staticMCPPost(a, url, token, "", mcpHostInitialize)
	if status != http.StatusOK || !strings.Contains(body, `"protocolVersion"`) || stateful != (session != "") {
		t.Fatalf("%s: initialize = %d, session %q: %s", url, status, session, body)
	}
	if !stateful {
		return ""
	}
	if status, _, body := staticMCPPost(a, url, token, session, `{"jsonrpc":"2.0","method":"notifications/initialized"}`); status != http.StatusAccepted {
		t.Fatalf("%s: initialized = %d: %s", url, status, body)
	}
	return session
}

// mcpHostJSON decodes a JSON answer, failing the test unless it is a 200.
func mcpHostJSON(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var doc map[string]any
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &doc) != nil {
		t.Fatalf("= %d %s", rec.Code, rec.Body)
	}
	return doc
}

// With mcp.host the web app's own host, the one host serves the web app and
// both MCP servers, by path, and hands that URL out everywhere.
func TestMCPHostIsTheWebAppsHost(t *testing.T) {
	a, ws, wsToken, supervisor, session := mcpHostApp(t, "agentrq.example.com")
	const app = "https://agentrq.example.com"

	// Both servers answer by path, each to its own token.
	mcpHostOpen(t, a, app+"/mcp/workspace", wsToken, true)
	coreSession := mcpHostOpen(t, a, app+"/mcp", supervisor, false)

	// The supervisor hands out the workspace URL on the same host.
	call := fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"workspace","arguments":{"action":"get","payload":{"id":%q}}}}`, monoflake.ID(ws).String())
	if _, _, body := staticMCPPost(a, app+"/mcp", supervisor, coreSession, call); !strings.Contains(body, app+"/mcp/workspace") {
		t.Errorf("workspace get = %s", body)
	}
	// So does the REST API, which the web app's connect instructions show.
	req := httptest.NewRequest(http.MethodGet, app+"/api/v1/workspaces/"+monoflake.ID(ws).String(), nil)
	req.AddCookie(&http.Cookie{Name: "at", Value: session})
	rec := httptest.NewRecorder()
	a.server.(http.Handler).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"`+app+`/mcp/workspace"`) {
		t.Errorf("GET workspace = %d %s", rec.Code, rec.Body)
	}
	// And the manifest.
	if body := mcpHostGet(a, app+"/.well-known/mcp.json").Body.String(); !strings.Contains(body, app+"/mcp") || strings.Contains(body, "mcp.example.com") {
		t.Errorf("manifest = %s", body)
	}

	// OAuth discovery on the app host, with the endpoints under /mcp.
	https := []string{"X-Forwarded-Proto", "https"}
	for path, want := range map[string]string{
		"/.well-known/oauth-protected-resource/mcp":           app + "/mcp",
		"/.well-known/oauth-protected-resource/mcp/workspace": app + "/mcp/workspace",
	} {
		if doc := mcpHostJSON(t, mcpHostGet(a, app+path, https...)); doc["resource"] != want {
			t.Errorf("%s: resource = %v, want %s", path, doc["resource"], want)
		}
	}
	for path, want := range map[string]string{
		"/.well-known/oauth-authorization-server":               app + "/mcp/oauth2/authorize",
		"/.well-known/oauth-authorization-server/mcp/workspace": app + "/mcp/workspace/oauth2/authorize",
	} {
		if doc := mcpHostJSON(t, mcpHostGet(a, app+path, https...)); doc["authorization_endpoint"] != want {
			t.Errorf("%s: authorization_endpoint = %v, want %s", path, doc["authorization_endpoint"], want)
		}
	}
	// An unsigned client is pointed at that metadata.
	if status, _, _ := staticMCPPost(a, app+"/mcp/workspace", "", "", mcpHostInitialize); status != http.StatusUnauthorized {
		t.Errorf("no token = %d, want 401", status)
	}

	// Every other page is still the web app.
	for _, path := range []string{"/", "/workspaces", "/settings/account"} {
		if rec := mcpHostGet(a, app+path, "Accept", "text/html"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<html") {
			t.Errorf("%s = %d %s, want the web app", path, rec.Code, rec.Body)
		}
	}

	// The default hosts are no longer this server's, and old workspace hosts
	// are like any other host: no 410.
	for _, url := range []string{"https://mcp.example.com/mcp", "https://app.example.com/", "https://1.mcp.example.com/"} {
		if rec := mcpHostGet(a, url); rec.Code != http.StatusNotFound {
			t.Errorf("%s = %d %s, want 404", url, rec.Code, rec.Body)
		}
	}
}

// With mcp.host a host of its own, that host answers MCP at every path, with
// its OAuth endpoints at the root, and the web app's host is BaseURL's.
func TestMCPHostIsAHostOfItsOwn(t *testing.T) {
	a, ws, wsToken, supervisor, _ := mcpHostApp(t, "agents.example.com")
	const mcp, app = "https://agents.example.com", "https://agentrq.example.com"

	mcpHostOpen(t, a, mcp+"/mcp/workspace", wsToken, true)
	coreSession := mcpHostOpen(t, a, mcp+"/mcp", supervisor, false)
	mcpHostOpen(t, a, mcp+"/", supervisor, false)
	call := fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"workspace","arguments":{"action":"get","payload":{"id":%q}}}}`, monoflake.ID(ws).String())
	if _, _, body := staticMCPPost(a, mcp+"/mcp", supervisor, coreSession, call); !strings.Contains(body, mcp+"/mcp/workspace") {
		t.Errorf("workspace get = %s", body)
	}

	doc := mcpHostJSON(t, mcpHostGet(a, mcp+"/.well-known/oauth-authorization-server", "X-Forwarded-Proto", "https"))
	if doc["authorization_endpoint"] != mcp+"/oauth2/authorize" {
		t.Errorf("authorization_endpoint = %v, want it at the root", doc["authorization_endpoint"])
	}
	if rec := mcpHostGet(a, app+"/", "Accept", "text/html"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<html") {
		t.Errorf("the web app = %d %s", rec.Code, rec.Body)
	}
	for _, url := range []string{"https://mcp.example.com/mcp", "https://app.example.com/", "https://1.mcp.example.com/"} {
		if rec := mcpHostGet(a, url); rec.Code != http.StatusNotFound {
			t.Errorf("%s = %d %s, want 404", url, rec.Code, rec.Body)
		}
	}
}

// AGENTRQ_MCP_HOST reaches mcp.host, in lowercase, and a server that can't
// serve it refuses to start, naming it.
func TestCheckConfigMCPHost(t *testing.T) {
	setConfigEnv(t)
	t.Setenv("AGENTRQ_DOMAIN", "example.com")
	t.Setenv("AGENTRQ_BASE_URL", "https://agentrq.example.com")
	t.Setenv("AGENTRQ_MCP_HOST", "AgentRQ.example.com")
	base := bundledConfig(t)
	if err := checkConfig(base); err != nil {
		t.Fatalf("the web app's host: %v", err)
	}
	cfg, err := LoadConfig(base)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := newDeployment(cfg).CoreMCPURL(), "https://agentrq.example.com/mcp"; got != want {
		t.Errorf("CoreMCPURL = %q, want %q", got, want)
	}
	for _, tc := range []struct{ key, block, want string }{
		{"mcp", `{"host":"agents.example.com"}`, ""},
		{"mcp", `{"host":"https://agentrq.example.com"}`, `mcp.host: "https://agentrq.example.com" is not a host name`},
		{"mcp", `{"host":"agents.example.org"}`, `mcp.host: "agents.example.org" and app.baseUrl "https://agentrq.example.com" must both be under app.domain`},
		{"app", `{"basePath":"/agentrq","baseUrl":"https://agentrq.example.com/agentrq"}`, `mcp.host: "agentrq.example.com" with app.basePath "/agentrq"`},
		{"app", `{"baseUrl":"https://other.example.com"}`, ""},
	} {
		svc, err := config.Overlay(base, map[string][]byte{tc.key: []byte(tc.block)})
		if err != nil {
			t.Fatal(err)
		}
		err = checkConfig(svc)
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s %s: %v, want %q", tc.key, tc.block, err, tc.want)
		}
	}
	t.Setenv("AGENTRQ_REGION", "us")
	if err := checkConfig(bundledConfig(t)); err == nil || !strings.Contains(err.Error(), `mcp.host: "agentrq.example.com" with region "us" can't be set in a region`) {
		t.Errorf("in a region: %v", err)
	}
}
