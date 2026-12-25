// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"bufio"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// Behind agentrq-rp, an audit line names the client the proxy names in
// X-Real-IP, through the real router and Fiber's adaptor; a peer that is not
// a trusted proxy is named itself, whatever header it writes.
func TestAnAuditLineNamesTheClientBehindTheProxy(t *testing.T) {
	a := newTestApp(t, func(cfg *Config) {
		cfg.Auth.RootAccessToken = testRootToken
		cfg.Network.TrustedProxies = "127.0.0.1"
	})
	// After New, which sets up the global logger.
	old := zlog.Logger
	t.Cleanup(func() { zlog.Logger = old })

	for _, tc := range []struct{ name, peer, want string }{
		{"from the proxy", "127.0.0.1:40000", "203.0.113.5"},
		{"from anyone else", "198.51.100.7:40000", "198.51.100.7"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			zlog.Logger = zerolog.New(&buf)
			req := httptest.NewRequest(http.MethodPost, "http://localhost/auth/admin/login", strings.NewReader(`{"token":"wrong"}`))
			req.Header.Set("Content-Type", "application/json")
			req.RemoteAddr = tc.peer
			req.Header.Set("X-Real-IP", "203.0.113.5")
			rec := httptest.NewRecorder()
			a.server.(http.Handler).ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("sign-in with a wrong token = %d %s", rec.Code, rec.Body.String())
			}

			var found bool
			sc := bufio.NewScanner(&buf)
			for sc.Scan() {
				var l map[string]any
				if json.Unmarshal(sc.Bytes(), &l) != nil || l["action"] != "admin.login" {
					continue
				}
				found = true
				if l["ip"] != tc.want || l["outcome"] != "failure" {
					t.Errorf("audit line %v, want ip %s", l, tc.want)
				}
			}
			if !found {
				t.Fatalf("no admin.login audit line in:\n%s", buf.String())
			}
		})
	}
}

// Root sign-in's tries are counted for the address the trusted-proxy
// middleware names, through the real router: another client behind the proxy
// has its own, and a header from anyone else buys no new one.
func TestRootSignInCountsTriesByTheTrustedAddress(t *testing.T) {
	a := newTestApp(t, func(cfg *Config) {
		cfg.Auth.RootAccessToken = testRootToken
		cfg.Auth.RootLoginEnabled = true
		cfg.Network.TrustedProxies = "127.0.0.1"
	})
	try := func(peer, realIP, forwardedFor, token string) int {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "http://localhost/api/v1/auth/root/login", strings.NewReader(`{"rootToken":"`+token+`"}`))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = peer
		req.Header.Set("X-Real-IP", realIP)
		req.Header.Set("X-Forwarded-For", forwardedFor)
		rec := httptest.NewRecorder()
		a.server.(http.Handler).ServeHTTP(rec, req)
		return rec.Code
	}

	const proxy, direct = "127.0.0.1:40000", "198.51.100.7:40000"
	for _, tc := range []struct {
		name, peer, realIP, forwardedFor, token string
		want                                    int
	}{
		{"a wrong token through the proxy", proxy, "203.0.113.5", "203.0.113.5", "wrong", http.StatusUnauthorized},
		{"the same client with the right one", proxy, "203.0.113.5", "203.0.113.5", testRootToken, http.StatusTooManyRequests},
		{"the same client naming another in X-Forwarded-For", proxy, "203.0.113.5", "203.0.113.9", testRootToken, http.StatusTooManyRequests},
		{"another client through the proxy", proxy, "203.0.113.6", "203.0.113.6", testRootToken, http.StatusOK},
		{"a wrong token directly", direct, "203.0.113.7", "203.0.113.7", "wrong", http.StatusUnauthorized},
		{"a wrong token over IPv6", "[2001:db8:1:2::1]:40000", "", "", "wrong", http.StatusUnauthorized},
		{"another address of the same IPv6 network", "[2001:db8:1:2::2]:40000", "", "", testRootToken, http.StatusTooManyRequests},
		{"another IPv6 network", "[2001:db8:1:3::1]:40000", "", "", testRootToken, http.StatusOK},
		{"the same peer with new headers", direct, "203.0.113.8", "203.0.113.8", testRootToken, http.StatusTooManyRequests},
	} {
		if got := try(tc.peer, tc.realIP, tc.forwardedFor, tc.token); got != tc.want {
			t.Errorf("%s = %d, want %d", tc.name, got, tc.want)
		}
	}
}

// The admin sign-in counts an IPv6 client by its network, as root sign-in
// does, through the real router.
func TestAdminSignInCountsAnIPv6NetworkOnce(t *testing.T) {
	a := newTestApp(t, func(cfg *Config) { cfg.Auth.RootAccessToken = testRootToken })
	for _, tc := range []struct {
		name, peer, token string
		want              int
	}{
		{"a wrong token", "[2001:db8:1:2::1]:40000", "wrong", http.StatusUnauthorized},
		{"another address of the same network", "[2001:db8:1:2:ffff::2]:40000", testRootToken, http.StatusTooManyRequests},
		{"another network", "[2001:db8:1:3::1]:40000", testRootToken, http.StatusOK},
	} {
		req := httptest.NewRequest(http.MethodPost, "http://localhost/auth/admin/login", strings.NewReader(`{"rootToken":"`+tc.token+`"}`))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = tc.peer
		rec := httptest.NewRecorder()
		a.server.(http.Handler).ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("%s = %d %s, want %d", tc.name, rec.Code, rec.Body.String(), tc.want)
		}
	}
}

// Root sign-in believes X-Requested-With because no other site's page can
// send it: CORS must never allow it.
func TestCORSAllowsNoOtherSiteXRequestedWith(t *testing.T) {
	a := newTestApp(t)
	req := httptest.NewRequest(http.MethodOptions, "http://localhost/api/v1/auth/root/login", nil)
	req.Header.Set("Origin", "http://evil.test")
	req.Header.Set("Access-Control-Request-Method", http.MethodPost)
	req.Header.Set("Access-Control-Request-Headers", "content-type,x-requested-with")
	rec := httptest.NewRecorder()
	a.server.(http.Handler).ServeHTTP(rec, req)
	allowed := strings.ToLower(rec.Header().Get("Access-Control-Allow-Headers"))
	if !strings.Contains(allowed, "content-type") || strings.Contains(allowed, "x-requested-with") || strings.Contains(allowed, "*") {
		t.Errorf("another site may send %q, want content-type and never x-requested-with", allowed)
	}
}

// A write an agent makes over its workspace's MCP server is audited as the
// agent's, through the real MCP handler: the client the server put in ctx
// reaches the controller that writes, so the line names neither the server
// nor nobody.
func TestAnMCPWriteIsAuditedAsTheAgents(t *testing.T) {
	env := newPinEnv(t, "claude-code", func(w *model.Workspace) { w.AllowAllCommands = true })
	old := zlog.Logger
	t.Cleanup(func() { zlog.Logger = old })
	var buf bytes.Buffer
	zlog.Logger = zerolog.New(&buf)

	id := env.create(t, map[string]any{"title": "Audited", "body": "a body nobody logs"})

	var found bool
	sc := bufio.NewScanner(&buf)
	for sc.Scan() {
		var l map[string]any
		if json.Unmarshal(sc.Bytes(), &l) != nil || l["audit"] != float64(1) || l["action"] != "workspace.task.allow_all.update" {
			continue
		}
		found = true
		if l["actor"] != "agent" || l["request_source"] != "mcp" || l["user_id"] != monoflake.ID(pinUserID).String() ||
			l["workspace_id"] != monoflake.ID(pinWorkspaceID).String() || l["task_id"] != monoflake.ID(id).String() || l["ip"] == nil {
			t.Errorf("audit line %v", l)
		}
	}
	if !found {
		t.Fatalf("no task.allow_all_update audit line in:\n%s", buf.String())
	}
	if strings.Contains(buf.String(), "a body nobody logs") {
		t.Error("the task's body was logged")
	}
}
