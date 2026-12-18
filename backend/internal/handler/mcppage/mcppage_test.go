// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcppage

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWants(t *testing.T) {
	for _, tc := range []struct {
		name, method, target, auth string
		accept                     []string
		want                       bool
	}{
		{"no accept", http.MethodGet, "/", "", nil, true},
		{"browser", http.MethodGet, "/", "", []string{"text/html,application/xhtml+xml,*/*;q=0.8"}, true},
		{"head", http.MethodHead, "/", "", []string{"*/*"}, true},
		{"post", http.MethodPost, "/", "", nil, false},
		{"delete", http.MethodDelete, "/", "", nil, false},
		{"event stream", http.MethodGet, "/", "", []string{"text/event-stream"}, false},
		{"json, any case", http.MethodGet, "/", "", []string{"Application/JSON"}, false},
		{"json in a second header", http.MethodGet, "/", "", []string{"text/html", "application/json"}, false},
		{"bearer", http.MethodGet, "/", "Bearer t", nil, false},
		{"query token", http.MethodGet, "/?token=t", "", nil, false},
	} {
		r := httptest.NewRequest(tc.method, tc.target, nil)
		for _, a := range tc.accept {
			r.Header.Add("Accept", a)
		}
		if tc.auth != "" {
			r.Header.Set("Authorization", tc.auth)
		}
		if got := Wants(r); got != tc.want {
			t.Errorf("%s: Wants = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestServe(t *testing.T) {
	page := New("test", `{{define "title"}}T{{end}}{{define "description"}}D{{end}}{{define "main"}}<p>{{.Endpoint}}</p>{{template "clients" .}}{{end}}`)
	for appURL, img := range map[string]string{"https://app.example": "https://app.example", "": "'none'"} {
		w := httptest.NewRecorder()
		Serve(w, page, Page{Name: "srv", Endpoint: "https://mcp.example/mcp", AppURL: appURL})

		if got := w.Header().Get("Content-Security-Policy"); got != CSP(img) {
			t.Errorf("%q: Content-Security-Policy = %q", appURL, got)
		}
		for header, want := range map[string]string{"Content-Type": "text/html; charset=utf-8", "X-Content-Type-Options": "nosniff", "Referrer-Policy": "no-referrer", "Cache-Control": "no-cache", "Vary": "Accept, Authorization"} {
			if got := w.Header().Get(header); got != want {
				t.Errorf("%q: %s = %q, want %q", appURL, header, got, want)
			}
		}
		body := w.Body.String()
		if !strings.Contains(body, "<title>T</title>") || !strings.Contains(body, "<h1>T</h1>") || !strings.Contains(body, `content="D"`) ||
			!strings.Contains(body, "codex mcp add srv --url https://mcp.example/mcp") {
			t.Errorf("%q: body = %s", appURL, body)
		}
		if strings.Contains(body, "<img") != (appURL != "") {
			t.Errorf("%q: logo shown = %v", appURL, strings.Contains(body, "<img"))
		}
	}
}

func TestMCPJSON(t *testing.T) {
	got := Page{Name: "agentrq-workspace", Endpoint: "https://mcp.example/mcp/workspace"}.MCPJSON()
	want := `{
  "mcpServers": {
    "agentrq-workspace": {
      "type": "http",
      "url": "https://mcp.example/mcp/workspace"
    }
  }
}
`
	if got != want {
		t.Errorf("MCPJSON = %q, want %q", got, want)
	}
}
