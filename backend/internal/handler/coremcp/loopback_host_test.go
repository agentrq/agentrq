// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/hosts"
)

// A reverse proxy on the same machine brings the deployment's own host in over
// loopback, which the front door marks; a rebinding host it never marks.
func TestSupervisorServerServesItsOwnHostOverLoopback(t *testing.T) {
	ps := NewServer(&mockEventCrud{}, "https://agentrq.example", nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host == "mcp.agentrq.example" {
			r = r.WithContext(hosts.WithOwnHost(r.Context()))
		}
		ps.Handler().ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)

	for host, want := range map[string]int{"mcp.agentrq.example": http.StatusOK, "evil.example": http.StatusForbidden} {
		if got := discoverAs(t, srv.URL, host); got != want {
			t.Errorf("Host %s over loopback answered %d, want %d", host, got, want)
		}
	}
}

// discoverAs is the status server/discover answers at url under host.
func discoverAs(t *testing.T, url, host string) int {
	t.Helper()
	body := `{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{"_meta":{` +
		`"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}}`
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Host = host
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", "2026-07-28")
	req.Header.Set("Mcp-Method", "server/discover")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}
