// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package leasegate

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// Lapsed, every request is answered 503 before its handler, as the API's
// error or, for a browser opening a page, as a plain sentence; an open path
// passes. Held, all pass.
func TestGate(t *testing.T) {
	lapsed := false
	handled := 0
	h := New(func() bool { return lapsed }, "/metrics")(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { handled++ }))
	call := func(method, path, accept string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, nil)
		if accept != "" {
			r.Header.Set("Accept", accept)
		}
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, r)
		return rr
	}

	if rr := call(http.MethodPost, "/api/v1/workspaces", "application/json"); rr.Code != http.StatusOK || handled != 1 {
		t.Fatalf("held: %d, %d handled", rr.Code, handled)
	}

	lapsed = true
	for _, tc := range []struct{ method, path, accept, contentType, body string }{
		{http.MethodPost, "/api/v1/workspaces", "application/json", "application/json",
			`{"error":{"message":"The server is waiting for its database and is not taking changes. Try again shortly.","code":503,"reason":"databaseAway"}}`},
		{http.MethodPost, "/mcp/workspace", "application/json, text/event-stream", "application/json",
			`{"error":{"message":"The server is waiting for its database and is not taking changes. Try again shortly.","code":503,"reason":"databaseAway"}}`},
		{http.MethodGet, "/workspaces", "text/html,application/xhtml+xml", "text/plain; charset=utf-8", Message},
	} {
		rr := call(tc.method, tc.path, tc.accept)
		if rr.Code != http.StatusServiceUnavailable || rr.Body.String() != tc.body {
			t.Errorf("%s %s: %d %q", tc.method, tc.path, rr.Code, rr.Body.String())
		}
		got := rr.Header()
		if got.Get("Content-Type") != tc.contentType || got.Get("Retry-After") != "5" || got.Get("Cache-Control") != "no-store" {
			t.Errorf("%s %s: headers %v", tc.method, tc.path, got)
		}
	}
	if handled != 1 {
		t.Errorf("%d requests reached the handler", handled)
	}
	if rr := call(http.MethodGet, "/metrics", ""); rr.Code != http.StatusOK || handled != 2 {
		t.Errorf("open path: %d, %d handled", rr.Code, handled)
	}
}
