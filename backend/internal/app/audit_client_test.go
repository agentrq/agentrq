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
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// lockedLog is a log the server's own jobs write while the test reads it.
type lockedLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *lockedLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

func (l *lockedLog) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Len()
}

func (l *lockedLog) Reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.buf.Reset()
}

// take gives what was written since the last take.
func (l *lockedLog) take() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	defer l.buf.Reset()
	return l.buf.String()
}

// Behind agentrq-rp, an audit line names the client the proxy names in
// X-Real-IP, through the real router and Fiber's adaptor; a peer that is not
// a trusted proxy is named itself, whatever header it writes.
func TestAnAuditLineNamesTheClientBehindTheProxy(t *testing.T) {
	// Set before the server starts, which keeps it: replacing the logger under
	// its running jobs is a data race that loses lines.
	var log lockedLog
	old := zlog.Logger
	t.Cleanup(func() { zlog.Logger = old })
	zlog.Logger = zerolog.New(&log)
	a := newTestApp(t, func(cfg *Config) {
		cfg.InTest = true // keeps the logger set above
		cfg.Auth.RootAccessToken = testRootToken
		cfg.Network.TrustedProxies = "127.0.0.1"
	})

	for _, tc := range []struct{ name, peer, want string }{
		{"from the proxy", "127.0.0.1:40000", "203.0.113.5"},
		{"from anyone else", "198.51.100.7:40000", "198.51.100.7"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log.take()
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
			logged := log.take()
			sc := bufio.NewScanner(strings.NewReader(logged))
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
				t.Fatalf("no admin.login audit line in:\n%s", logged)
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

// A page of the server's own is never taken for another site's at either
// sign-in, through the real router: over plain HTTP, behind a proxy that keeps
// or changes the Host, and at both hosts of a home region. No Sec-Fetch-Site,
// as browsers send none over plain HTTP.
func TestRootTokenSignInsKnowTheServersOwnPages(t *testing.T) {
	type request struct {
		host, origin string
		want         int
	}
	base := func(cfg *Config) { cfg.Auth.RootAccessToken, cfg.Auth.RootLoginEnabled = testRootToken, true }
	domain := func(cfg *Config) { cfg.App.Domain, cfg.App.BaseURL = "example.com", "http://app.example.com:8000" }
	home := func(cfg *Config) {
		cfg.App.Domain, cfg.App.BaseURL, cfg.App.CookieSecure, cfg.Regions = "example.com", defaultBaseURL, "true", regionConfig("us", true)
	}
	for _, server := range []struct {
		name      string
		configure func(*Config)
		requests  []request
	}{
		{"local", func(*Config) {}, []request{
			{"localhost:2026", "http://localhost:2026", http.StatusOK},
			{"127.0.0.1:2026", "http://127.0.0.1:2026", http.StatusOK},
			{"localhost:2026", "http://evil.test", http.StatusForbidden},
		}},
		{"plain HTTP on a domain", domain, []request{
			{"app.example.com:8000", "http://app.example.com:8000", http.StatusOK},
			{"localhost:2026", "http://app.example.com:8000", http.StatusOK},
			{"example.com", "http://example.com", http.StatusOK},
			{"app.example.com:8000", "http://blog.example.com", http.StatusForbidden},
			{"localhost:2026", "http://blog.example.com", http.StatusForbidden},
		}},
		{"a home region", home, []request{
			{"us.app.example.com", "https://us.app.example.com", http.StatusOK},
			{"app.example.com", "https://app.example.com", http.StatusOK},
			{"localhost:2026", "https://us.app.example.com", http.StatusOK},
			{"localhost:2026", "https://app.example.com", http.StatusOK},
			{"us.app.example.com", "https://eu.app.example.com", http.StatusForbidden},
			{"app.example.com", "https://blog.example.com", http.StatusForbidden},
		}},
	} {
		t.Run(server.name, func(t *testing.T) {
			a := newTestApp(t, base, server.configure)
			for _, path := range []string{"/auth/admin/login", "/api/v1/auth/root/login"} {
				for i, tc := range server.requests {
					try := func(origin string) int {
						req := httptest.NewRequest(http.MethodPost, "http://"+tc.host+path, strings.NewReader(`{"rootToken":"`+testRootToken+`"}`))
						req.Header.Set("Content-Type", "application/json")
						req.Header.Set("Origin", origin)
						req.RemoteAddr = "198.51.100." + strconv.Itoa(i+1) + ":40000"
						rec := httptest.NewRecorder()
						a.server.(http.Handler).ServeHTTP(rec, req)
						return rec.Code
					}
					if got := try(tc.origin); got != tc.want {
						t.Errorf("%s at %s from %s = %d, want %d", path, tc.host, tc.origin, got, tc.want)
					}
					if tc.want == http.StatusForbidden {
						if got := try("http://" + tc.host); got != http.StatusOK {
							t.Errorf("%s: the person's own try after one from %s = %d, want 200", path, tc.origin, got)
						}
					}
				}
			}
		})
	}
}

// Many tries at once are one try: only one of them is checked.
func TestRootTokenSignInsCheckOneOfManyTriesAtOnce(t *testing.T) {
	a := newTestApp(t, func(cfg *Config) { cfg.Auth.RootAccessToken, cfg.Auth.RootLoginEnabled = testRootToken, true })
	for _, path := range []string{"/auth/admin/login", "/api/v1/auth/root/login"} {
		var checked atomic.Int32
		var wg sync.WaitGroup
		for i := range 50 {
			wg.Go(func() {
				req := httptest.NewRequest(http.MethodPost, "http://localhost"+path, strings.NewReader(`{"rootToken":"wrong"}`))
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("X-Real-IP", "203.0.113."+strconv.Itoa(i))
				req.Header.Set("X-Forwarded-For", "203.0.113."+strconv.Itoa(i))
				req.RemoteAddr = "[2001:db8:1:2::" + strconv.Itoa(i+1) + "]:40000"
				rec := httptest.NewRecorder()
				a.server.(http.Handler).ServeHTTP(rec, req)
				if rec.Code != http.StatusTooManyRequests {
					checked.Add(1)
				}
			})
		}
		wg.Wait()
		if got := checked.Load(); got != 1 {
			t.Errorf("%s checked %d of 50 tries at once, want 1", path, got)
		}
	}
}

// Both sign-ins and signing out believe X-Requested-With because no other site's page can
// send it: CORS must never allow it.
func TestCORSAllowsNoOtherSiteXRequestedWith(t *testing.T) {
	a := newTestApp(t)
	for _, path := range []string{"/auth/admin/login", "/api/v1/auth/root/login", "/api/v1/auth/logout"} {
		req := httptest.NewRequest(http.MethodOptions, "http://localhost"+path, nil)
		req.Header.Set("Origin", "http://evil.test")
		req.Header.Set("Access-Control-Request-Method", http.MethodPost)
		req.Header.Set("Access-Control-Request-Headers", "content-type,x-requested-with")
		rec := httptest.NewRecorder()
		a.server.(http.Handler).ServeHTTP(rec, req)
		allowed := strings.ToLower(rec.Header().Get("Access-Control-Allow-Headers"))
		if !strings.Contains(allowed, "content-type") || strings.Contains(allowed, "x-requested-with") || strings.Contains(allowed, "*") {
			t.Errorf("%s: another site may send %q, want content-type and never x-requested-with", path, allowed)
		}
	}
}

// A write an agent makes over its workspace's MCP server is audited as the
// agent's, through the real MCP handler: the client the server put in ctx
// reaches the controller that writes, so the line names neither the server
// nor nobody.
func TestAnMCPWriteIsAuditedAsTheAgents(t *testing.T) {
	env := newPinEnv(t, "claude-code", func(w *model.Workspace) { w.AllowAllCommands = true })
	buf := captureLog(t)

	id := env.create(t, map[string]any{"title": "Audited", "body": "a body nobody logs"})

	var found bool
	sc := bufio.NewScanner(strings.NewReader(buf.String()))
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
