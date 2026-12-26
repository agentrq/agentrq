// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

// The running server in eu: every endpoint a token opens refuses another
// region's, and one from before there were regions, naming the URL to use. The
// regions here share their keys, so only the region tells the tokens apart.
func TestEveryEndpointRefusesAnotherRegionsToken(t *testing.T) {
	a := newTestApp(t, func(cfg *Config) {
		cfg.App.Domain, cfg.App.BaseURL, cfg.App.CookieSecure, cfg.Regions = "example.com", defaultBaseURL, "true", regionConfig("eu", false)
	}, signingIn(t))
	const user, ws = int64(4_400_001), int64(4_400_002)
	repo := base.New(a.db)
	if _, err := repo.CreateUser(context.Background(), model.User{ID: user, Email: "region@example.com", Name: "Region"}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CreateWorkspace(context.Background(), model.Workspace{ID: ws, UserID: user, Name: "W"}); err != nil {
		t.Fatal(err)
	}
	userID, wsID := monoflake.ID(user).String(), monoflake.ID(ws).String()

	const initialize = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`
	send := func(method, url, bearer, cookie string) (int, string) {
		req := httptest.NewRequest(method, url, strings.NewReader(initialize))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: "at", Value: cookie})
		}
		rec := httptest.NewRecorder()
		a.server.(http.Handler).ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}
	workspace := func(s auth.TokenService) (string, error) { return s.CreateMCPToken(userID, wsID, "access") }
	supervisor := func(s auth.TokenService) (string, error) {
		return s.CreateSupervisorToken(userID, auth.SupervisorResource, "access")
	}
	session := func(s auth.TokenService) (string, error) {
		return s.CreateToken(userID, "region@example.com", "Region", "")
	}

	for name, e := range map[string]struct {
		method, url string
		mint        func(auth.TokenService) (string, error)
		cookie      bool
		accepted    int
		refused     int
		path        string // of the URL a refusal names, with its service
	}{
		"workspace MCP": {http.MethodPost, "http://eu.mcp.example.com/mcp/workspace", workspace, false, http.StatusOK, http.StatusForbidden, "mcp.example.com/mcp/workspace"},
		"core MCP":      {http.MethodPost, "http://eu.mcp.example.com/mcp", supervisor, false, http.StatusOK, http.StatusForbidden, "mcp.example.com/mcp"},
		"native ACP":    {http.MethodGet, "http://eu.mcp.example.com/api/acp/v1", workspace, false, http.StatusUpgradeRequired, http.StatusForbidden, "mcp.example.com/mcp/workspace"},
		"REST":          {http.MethodGet, "http://eu.app.example.com/api/v1/auth/user", session, true, http.StatusOK, http.StatusUnauthorized, "app.example.com"},
	} {
		t.Run(name, func(t *testing.T) {
			for _, c := range []struct{ region, says string }{
				{"eu", ""},
				{"us", "(us): use https://us." + e.path},
				{"", "(the home one, as it names none): use https://" + e.path},
			} {
				token, err := e.mint(auth.NewTokenService(auth.TokenConfig{APISecret: "acp-test-secret", MCPSecret: "acp-test-secret", Region: auth.Region{ID: c.region}}))
				if err != nil {
					t.Fatal(err)
				}
				bearer, cookie := token, ""
				if e.cookie {
					bearer, cookie = "", token
				}
				want := e.refused
				if c.says == "" {
					want = e.accepted
				}
				status, body := send(e.method, e.url, bearer, cookie)
				// The URL ends there: a longer one is another service's.
				_, after, found := strings.Cut(body, c.says)
				if status != want || !found || c.says != "" && !strings.ContainsAny(after[:1], "\"\n") {
					t.Errorf("region %q = %d %s, want %d saying %q", c.region, status, body, want, c.says)
				}
			}
		})
	}
}
