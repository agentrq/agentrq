// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/mustafaturan/monoflake"
)

// A server on a parent domain sets its session cookies for every host below it,
// so a browser signed in there too sends this server two of each name, the older
// first. This server takes its own, wherever it is in the list, and never the
// other one.
func TestSignedInBesideAServerOnTheParentDomain(t *testing.T) {
	a := newTestApp(t, func(cfg *Config) {
		cfg.App.Domain, cfg.App.BaseURL, cfg.App.CookieSecure = "sub.example.com", "https://app.sub.example.com", "true"
		cfg.Ratelimit.Enabled = false
	}, keepingAccounts(t), signingIn(t))
	const user, ws, host, sess = int64(4_500_001), int64(4_500_002), int64(4_500_003), int64(4_500_004)
	repo := testRepo(a)
	ctx := context.Background()
	if _, err := repo.CreateUser(ctx, model.User{ID: user, Email: "sub@example.com", Name: "Sub"}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CreateWorkspace(ctx, model.Workspace{ID: ws, UserID: user, Name: "W"}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CreateMachine(ctx, model.Machine{ID: host, UserID: user, Name: "M"}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CreateSession(ctx, model.Session{ID: sess, MachineID: host, WorkspaceID: ws, UserID: user}, false); err != nil {
		t.Fatal(err)
	}

	mint := func(secret string) (at, rt string) {
		t.Helper()
		s := auth.NewTokenService(auth.TokenConfig{APISecret: secret, MCPSecret: secret})
		id := monoflake.ID(user).String()
		at, err := s.CreateToken(id, id, "sub@example.com", "Sub", "")
		if err != nil {
			t.Fatal(err)
		}
		if rt, err = s.CreateRefreshToken(id); err != nil {
			t.Fatal(err)
		}
		return at, rt
	}
	own, ownRefresh := mint("acp-test-secret")
	other, otherRefresh := mint("the-parent-servers-secret")

	srv := httptest.NewServer(a.server.(http.Handler))
	t.Cleanup(srv.Close)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	// send is a request for https://app.sub.example.com, as the proxy in front
	// would make it, carrying cookies exactly as written.
	send := func(t *testing.T, method, path, cookies string) (*http.Response, string) {
		t.Helper()
		// Cancelled with the test: an event stream stays open.
		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)
		req, err := http.NewRequestWithContext(ctx, method, srv.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = "app.sub.example.com"
		req.Header.Set("X-Forwarded-Proto", "https")
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		req.Header.Set("Cookie", cookies)
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.Header.Get("Content-Type") == "text/event-stream" {
			return res, ""
		}
		body, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res, string(body)
	}

	const consent = "?redirect_uri=cursor://callback&response_type=code&state=s&code_challenge=47DEQpj8HBSa-_TImW-5JCeuQeRkm5NMpJWZG3hSuFU&code_challenge_method=S256"
	routes := []struct {
		name, path string
		signedIn   func(*http.Response, string) bool
	}{
		{"current user", "/api/v1/auth/user", func(r *http.Response, _ string) bool { return r.StatusCode == http.StatusOK }},
		{"event stream", "/api/v1/events/stream", func(r *http.Response, _ string) bool { return r.StatusCode == http.StatusOK }},
		// Signed in, the session is found, and no machine is connected.
		{"terminal", "/api/v1/sessions/" + monoflake.ID(sess).String() + "/terminal", func(r *http.Response, _ string) bool { return r.StatusCode == http.StatusConflict }},
		{"core MCP consent", "/mcp/oauth2/authorize" + consent, func(r *http.Response, body string) bool {
			return r.StatusCode == http.StatusOK && strings.Contains(body, "sub@example.com")
		}},
		{"workspace MCP consent", "/mcp/workspace/oauth2/authorize" + consent + "&resource=" + url.QueryEscape("https://app.sub.example.com/mcp/workspace"), func(r *http.Response, body string) bool {
			return r.StatusCode == http.StatusOK && strings.Contains(body, "sub@example.com")
		}},
	}

	for order, cookies := range map[string]string{
		"the other server's first": "at=" + other + "; at=" + own,
		"this server's first":      "at=" + own + "; at=" + other,
	} {
		for _, r := range routes {
			t.Run(r.name+", "+order, func(t *testing.T) {
				if res, body := send(t, http.MethodGet, r.path, cookies); !r.signedIn(res, body) {
					t.Errorf("%d %.200s", res.StatusCode, body)
				}
			})
		}
	}
	for _, r := range routes {
		t.Run(r.name+", the other server's alone", func(t *testing.T) {
			if res, body := send(t, http.MethodGet, r.path, "at="+other); r.signedIn(res, body) {
				t.Errorf("signed in: %d %.200s", res.StatusCode, body)
			}
		})
	}

	// removed is the cookies the answer removes, as name@domain.
	removed := func(res *http.Response) []string {
		var out []string
		for _, c := range res.Cookies() {
			if c.Value == "" {
				out = append(out, c.Name+"@"+c.Domain)
			}
		}
		slices.Sort(out)
		return slices.Compact(out)
	}
	for order, cookies := range map[string]string{
		"the other server's first": "rt=" + otherRefresh + "; rt=" + ownRefresh,
		"this server's first":      "rt=" + ownRefresh + "; rt=" + otherRefresh,
	} {
		t.Run("refresh, "+order, func(t *testing.T) {
			res, body := send(t, http.MethodPost, "/api/v1/auth/refresh", cookies)
			renewed := slices.ContainsFunc(res.Cookies(), func(c *http.Cookie) bool { return c.Name == "at" && c.Value != "" })
			if res.StatusCode != http.StatusOK || !renewed {
				t.Errorf("%d %s, set %v", res.StatusCode, body, res.Header["Set-Cookie"])
			}
		})
	}
	t.Run("sign-out removes this server's cookies alone", func(t *testing.T) {
		res, body := send(t, http.MethodPost, "/api/v1/auth/logout", "at="+other+"; at="+own)
		if res.StatusCode != http.StatusNoContent {
			t.Fatalf("%d %s", res.StatusCode, body)
		}
		gone := removed(res)
		for _, name := range []string{"at", "rt"} {
			if !slices.Contains(gone, name+"@.sub.example.com") {
				t.Errorf("kept this server's %s: removed %q", name, gone)
			}
		}
		for _, c := range gone {
			if _, domain, _ := strings.Cut(c, "@"); domain != "" && domain != ".sub.example.com" {
				t.Errorf("removed %s", c)
			}
		}
	})
}
