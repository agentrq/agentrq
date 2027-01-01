// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package licenselock

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/license"
)

type state license.State

func (s state) State(context.Context) license.State { return license.State(s) }

var ok = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })

func serve(h http.Handler, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func TestALockedServerRefusesTheUsersAPIAndTheAgents(t *testing.T) {
	h := New(state{Edition: license.Commercial, Status: license.StatusExpired, Locked: true}, []string{"mcp.example.com"})(ok)
	for _, p := range []string{"/api/v1/workspaces", "/API/v1/Workspaces", "/api/acp/v1", "/api/v1/daemon/connect", "/mcp", "/mcp/abc", "/mcp/workspace", "/mcp/workspace/",
		"/slack/events", "/slack/commands", "/slack/interactions", "/slack/oauth/callback",
		"/api/v1/public/addons/shop/webhook", "/api/v1/public/addons/shop/other/unsubscribe", "/api/v1/workspaces/unsubscribe"} {
		rec := serve(h, p)
		if rec.Code != http.StatusForbidden || rec.Header().Get(Header) != "locked" ||
			rec.Body.String() != `{"error":{"message":"This server's license has expired. Ask the server's admin to renew it.","code":403}}`+"\n" {
			t.Errorf("%s = %d %q %s", p, rec.Code, rec.Header().Get(Header), rec.Body)
		}
	}
	for _, p := range []string{"/api/v1/auth/user", "/API/v1/Auth/refresh", "/admin/v1/license", "/auth/admin/login", "/", "/workspaces", "/mcpx", "/slack/callback", "/api/v1/email/unsubscribe", "/API/v1/Email/unsubscribe",
		"/api/v1/public/addons/shop/unsubscribe", "/API/v1/Public/addons/shop/Unsubscribe"} {
		if rec := serve(h, p); rec.Code != http.StatusTeapot {
			t.Errorf("%s = %d, want it through", p, rec.Code)
		}
	}
}

// CoreMCP answers on its own host at every path, "/" included, which the
// paths alone would let through.
func TestALockedServerRefusesEveryPathOnCoreMCPsHost(t *testing.T) {
	h := New(state{Edition: license.Commercial, Status: license.StatusInvalid, Locked: true}, []string{"mcp.example.com"})(ok)
	for _, u := range []string{"https://mcp.example.com/", "https://MCP.Example.com:8443/", "https://mcp.example.com/oauth2/token", "https://mcp.example.com/mcp/workspace", "https://mcp.example.com/robots.txt"} {
		if rec := serve(h, u); rec.Code != http.StatusForbidden || rec.Header().Get(Header) != "locked" {
			t.Errorf("%s = %d, want the lock", u, rec.Code)
		}
	}
	for _, u := range []string{"https://app.example.com/", "https://example.com/", "https://amcp.example.com/"} {
		if rec := serve(h, u); rec.Code != http.StatusTeapot {
			t.Errorf("%s = %d, want it through", u, rec.Code)
		}
	}
	// A local domain has no CoreMCP host: there it is /mcp, which the paths cover.
	if rec := serve(New(state{Locked: true}, nil)(ok), "https://mcp.example.com/"); rec.Code != http.StatusTeapot {
		t.Errorf("no CoreMCP host = %d, want it through", rec.Code)
	}
}

func TestAnUnlockedServerOrNoLicenseLetsAllThrough(t *testing.T) {
	for _, h := range []http.Handler{New(state{Edition: license.Commercial, Status: license.StatusExpired}, []string{"mcp.example.com"})(ok), New(nil, []string{"mcp.example.com"})(ok)} {
		if rec := serve(h, "/api/v1/workspaces"); rec.Code != http.StatusTeapot {
			t.Errorf("= %d", rec.Code)
		}
	}
}

func TestMessage(t *testing.T) {
	if got := Message(license.State{Status: license.StatusInvalid}); got != "This server's license is not valid. Ask the server's admin." {
		t.Error(got)
	}
}
