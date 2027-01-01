// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package server

import (
	"bufio"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAPathIsReadTheSameWayOrRefused(t *testing.T) {
	routed := false
	s, err := New(Params{
		Config: Config{Port: 3000},
		Router: http.HandlerFunc(func(http.ResponseWriter, *http.Request) { routed = true }),
	})
	if err != nil {
		t.Fatal(err)
	}
	for line, want := range map[string]bool{
		"CONNECT //x/api/v1/workspaces":        false,
		"CONNECT /api//v1/workspaces":          false,
		"CONNECT /api/v1/workspaces":           false,
		"CONNECT localhost:443":                false,
		"OPTIONS /api/v1/workspaces":           true,
		"GET /api/v1/workspaces":               true,
		"GET /api/v1/workspaces/":              true,
		"GET //api/v1//workspaces":             true,
		"GET /.well-known/oauth":               true,
		"GET /a/b..c/...":                      true,
		"GET /storage/skills/1/a%2Fb.md":       true,
		"GET /api/v1/x;y.":                     true,
		"GET /api/v1/x%23y":                    true,
		"GET /api/v1/x?to=/../#a":              true,
		"GET /api/v1/a/../workspaces":          false,
		"GET /api/v1/a/%2e%2e/workspaces":      false,
		"GET /api/v1/a/.%2E/workspaces":        false,
		"GET /api/v1/x/%2e%2e%2f%2e%2e/y":      false,
		"GET /%2e/api/v1/workspaces":           false,
		"GET /api/v1/workspaces/.":             false,
		"GET /api/v1/a%2F..%2Fworkspaces":      false,
		"GET /api/v1/a/a%2fb/%2e%2e/workspace": false,
		"GET /mcp#x":                           false,
	} {
		routed = false
		// As a server reads it from the wire, dot segments and "#" and all.
		r, err := http.ReadRequest(bufio.NewReader(strings.NewReader(line + " HTTP/1.1\r\nHost: localhost\r\n\r\n")))
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		s.(http.Handler).ServeHTTP(w, r)
		if routed != want {
			t.Errorf("%s: routed %v, want %v", line, routed, want)
		}
		if !want && (w.Code != http.StatusBadRequest || w.Body.String() != errPathTwoWays) {
			t.Errorf("%s: %d %s", line, w.Code, w.Body)
		}
	}
}
