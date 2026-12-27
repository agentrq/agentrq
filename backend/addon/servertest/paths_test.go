// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"bufio"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The whole server: such a path reaches no route.
func TestAPathTheRouterWouldReadAnotherWayIsRefused(t *testing.T) {
	s := start(t, Options{})
	send := func(line string) int {
		r, err := http.ReadRequest(bufio.NewReader(strings.NewReader(line + " HTTP/1.1\r\nHost: localhost\r\n\r\n")))
		if err != nil {
			t.Fatal(err)
		}
		s.SignIn(r, alice)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w.Code
	}
	if got := send("GET /api/v1/workspaces"); got != http.StatusOK {
		t.Fatalf("a plain path: %d", got)
	}
	for _, line := range []string{"GET /x/%2e%2e/api/v1/workspaces", "GET /%2e/api/v1/workspaces", "GET /api/v1/workspaces/.", "GET /api/v1/workspaces#", "CONNECT //x/api/v1/workspaces", "CONNECT /api//v1/workspaces"} {
		if got := send(line); got != http.StatusBadRequest {
			t.Errorf("%s: %d", line, got)
		}
	}
}
