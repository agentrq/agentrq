// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/handler/mcppage"
)

func staticPageRequest(method, host, target, accept string) *http.Request {
	r := httptest.NewRequest(method, target, nil)
	r.Host = host
	r.Header.Set("X-Forwarded-Proto", "https")
	if accept != "" {
		r.Header.Set("Accept", accept)
	}
	return r
}

// A person who opens the URL in a browser gets the page, on the host they
// opened, CoreMCP's included.
func TestStaticPage_Browsers(t *testing.T) {
	mux := staticMux(streamTokens, newPickCrud())
	for _, tc := range []struct {
		name, method, host, path, accept string
		cookie                           bool
	}{
		{"no accept", http.MethodGet, staticHost, "/mcp/workspace", "", false},
		{"browser", http.MethodGet, staticHost, "/mcp/workspace", "text/html,application/xhtml+xml,*/*;q=0.8", false},
		{"trailing slash", http.MethodGet, staticHost, "/mcp/workspace/", "*/*", false},
		{"another host", http.MethodGet, "agentrq.example", "/mcp/workspace", "text/html", false},
		// A signed-in browser sends its session cookie, which is not a token here.
		{"signed in", http.MethodGet, staticHost, "/mcp/workspace", "text/html", true},
		{"head", http.MethodHead, staticHost, "/mcp/workspace", "text/html", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := staticPageRequest(tc.method, tc.host, tc.path, tc.accept)
			if tc.cookie {
				r.AddCookie(&http.Cookie{Name: "at", Value: "session"})
			}
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r)

			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200: %s", w.Code, w.Body.String())
			}
			for header, want := range map[string]string{
				"Content-Type":            "text/html; charset=utf-8",
				"Content-Security-Policy": mcppage.CSP("https://app.agentrq.com"),
				"X-Frame-Options":         "DENY",
				"WWW-Authenticate":        "",
			} {
				if got := w.Header().Get(header); got != want {
					t.Errorf("%s = %q, want %q", header, got, want)
				}
			}
			endpoint := "https://" + tc.host + "/mcp/workspace"
			page := w.Body.String()
			for _, want := range []string{
				"<title>AgentRQ workspace MCP server</title>",
				`<img src="https://app.agentrq.com/agentrq.png" alt="">`,
				`<p class="url"><code>` + endpoint + "</code></p>",
				"One MCP URL for every AgentRQ workspace",
				`Copy the setup from the workspace's page in <a href="https://app.agentrq.com">AgentRQ</a>`,
				"sign in. AgentRQ then asks which workspace to connect.",
				"claude mcp add --transport http agentrq-workspace " + endpoint,
				"codex mcp add agentrq-workspace --url " + endpoint,
				"gemini mcp add --transport http agentrq-workspace " + endpoint,
				`<a href="https://app.agentrq.com">Open AgentRQ</a>`,
				`<a href="https://agentrq.com/docs">Docs</a>`,
			} {
				if !strings.Contains(page, want) {
					t.Errorf("the page lacks %q", want)
				}
			}
			checkMCPJSON(t, page, "agentrq-workspace", endpoint)
			// "agentrq" is the account-wide server at /mcp.
			for _, never := range []string{"<script", "region", "Region", "EU", "add agentrq ", "add --transport http agentrq ", "&#34;agentrq&#34;"} {
				if strings.Contains(page, never) {
					t.Errorf("the page carries %q", never)
				}
			}
		})
	}
}

// TestStaticPage_NoAppURL checks a server with no app URL shows no logo and
// links nowhere it has no address for.
func TestStaticPage_NoAppURL(t *testing.T) {
	w := httptest.NewRecorder()
	(&handler{}).staticHandler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/mcp/workspace", nil))

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if got, want := w.Header().Get("Content-Security-Policy"), mcppage.CSP("'none'"); got != want {
		t.Errorf("Content-Security-Policy = %q, want %q", got, want)
	}
	page := w.Body.String()
	for _, never := range []string{"<img", "Open AgentRQ", `<a href="">`} {
		if strings.Contains(page, never) {
			t.Errorf("the page carries %q with no app URL", never)
		}
	}
	if !strings.Contains(page, "page in AgentRQ: it carries") || !strings.Contains(page, "<code>http://example.com/mcp/workspace</code>") {
		t.Error("the page lacks the setup step or the endpoint the browser asked for")
	}
}

// TestStaticPage_MCPClients checks MCP clients see no change: the 401 with
// the challenge that names the OAuth metadata, which still answers.
func TestStaticPage_MCPClients(t *testing.T) {
	mux := staticMux(streamTokens, newPickCrud())
	endpoint := "https://" + staticHost + "/mcp/workspace"
	prm := "https://" + staticHost + "/.well-known/oauth-protected-resource/mcp/workspace"
	wantChallenge := fmt.Sprintf(`Bearer realm=%q, resource_metadata=%q, scope=%q`, endpoint, prm, oauthScope)
	for _, tc := range []struct {
		name, method, path, accept, auth, says string
	}{
		{"post", http.MethodPost, "/mcp/workspace", "application/json, text/event-stream", "", msgTokenRequired},
		{"post, any accept", http.MethodPost, "/mcp/workspace", "*/*", "", msgTokenRequired},
		{"event stream", http.MethodGet, "/mcp/workspace", "text/event-stream", "", msgTokenRequired},
		{"json", http.MethodGet, "/mcp/workspace", "Application/JSON", "", msgTokenRequired},
		{"both", http.MethodGet, "/mcp/workspace/", "application/json, text/event-stream", "", msgTokenRequired},
		{"bearer token", http.MethodGet, "/mcp/workspace", "", "Bearer bad", msgUnauthorized},
		{"query token", http.MethodGet, "/mcp/workspace?token=bad", "text/html", "", msgUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := staticPageRequest(tc.method, staticHost, tc.path, tc.accept)
			if tc.auth != "" {
				r.Header.Set("Authorization", tc.auth)
			}
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r)

			if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), tc.says) {
				t.Fatalf("= %d %s, want 401 %q", w.Code, w.Body.String(), tc.says)
			}
			if got := w.Header().Get("WWW-Authenticate"); got != wantChallenge {
				t.Errorf("WWW-Authenticate = %q, want %q", got, wantChallenge)
			}
			if got := w.Header().Get("Content-Type"); got != "application/json" {
				t.Errorf("Content-Type = %q, want application/json", got)
			}
		})
	}

	// The challenge's metadata still answers, for a browser too.
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, staticPageRequest(http.MethodGet, staticHost, strings.TrimPrefix(prm, "https://"+staticHost), "text/html"))
	var doc struct {
		Resource string `json:"resource"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &doc) != nil || doc.Resource != endpoint {
		t.Errorf("the metadata answered %d %s, want the resource %s", w.Code, w.Body.String(), endpoint)
	}
}

// checkMCPJSON parses the page's .mcp.json snippet, which must add the server
// as name at endpoint, pretty-printed with one key per line.
func checkMCPJSON(t *testing.T, page, name, endpoint string) {
	t.Helper()
	_, after, _ := strings.Cut(page, `<pre class="mcp-json">`)
	snippet, _, found := strings.Cut(after, "</pre>")
	snippet = html.UnescapeString(snippet)
	var cfg struct {
		MCPServers map[string]struct{ Type, URL string } `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(snippet), &cfg); !found || err != nil {
		t.Fatalf("the page's .mcp.json does not parse (%v): %q", err, snippet)
	}
	if s := cfg.MCPServers[name]; len(cfg.MCPServers) != 1 || s.Type != "http" || s.URL != endpoint {
		t.Errorf(".mcp.json = %+v, want only %s at %s", cfg.MCPServers, name, endpoint)
	}
	want := "{\n  \"mcpServers\": {\n    \"" + name + "\": {\n      \"type\": \"http\",\n      \"url\": \"" + endpoint + "\"\n    }\n  }\n}\n"
	if snippet != want {
		t.Errorf(".mcp.json = %q, want %q", snippet, want)
	}
}
