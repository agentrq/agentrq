// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

// mcpStatus is what the workspace MCP server answers a request with token, in
// its header or its query, all from one address.
func mcpStatus(s *Server, token string, inQuery bool) int {
	target := "http://localhost/mcp/workspace"
	if inQuery {
		target += "?token=" + token
	}
	r := httptest.NewRequest(http.MethodPost, target, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	if !inQuery {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w.Code
}

// A token whose workspace is gone has a good signature still, which only the
// endpoint's read of the database tells from any other. It leaves the counts of
// its address and ends at its agent's limit, then at the one of all agents.
func TestARevokedAgentTokenIsLimitedAsAnyOther(t *testing.T) {
	s := start(t, Options{Config: map[string]string{
		"ratelimit": "{enabled: true, maxPerIP: 1, maxPerUser: 100, maxPerAgent: 2, maxPerUserAgents: 3, window: 1h}",
		// Fewer than all requests here, and no fewer than one agent's.
		"ddos": "{enabled: true, maxRequestsPerSecond: 4, blockDuration: 1h}",
	}})
	token := func(workspace int64) string {
		token, err := s.tokens.CreateMCPToken(b62(alice), "", b62(workspace), "access")
		s.must(err)
		return token
	}
	gone, other := token(987654321), token(987654322)
	for i, step := range []struct {
		token   string
		inQuery bool
		refused bool
	}{{gone, false, false}, {gone, true, false}, {gone, false, true}, {gone, true, true}, {other, true, false}, {other, true, true}, {other, false, true}} {
		got := mcpStatus(s, step.token, step.inQuery)
		if got == http.StatusOK || (got == http.StatusTooManyRequests) != step.refused {
			t.Errorf("request %d: got %d, limited should be %v", i+1, got, step.refused)
		}
	}
}

// Anybody may register an OAuth client, and its id is signed with the key of
// the agents' tokens. Presented as one, it stays in the counts of its address.
func TestAClientIDIsNoAgentToken(t *testing.T) {
	s := start(t, Options{Config: map[string]string{
		"ratelimit": "{enabled: true, maxPerIP: 3, maxPerUser: 100, window: 1h}",
	}})
	r := httptest.NewRequest(http.MethodPost, "http://localhost/mcp/workspace/oauth2/register", strings.NewReader(`{"client_name":"x","redirect_uris":["http://localhost:1/cb"]}`))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	var client struct {
		ID string `json:"client_id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &client); err != nil || client.ID == "" {
		t.Fatalf("no client registered: %d %s", w.Code, w.Body)
	}
	for i, want := range []int{http.StatusUnauthorized, http.StatusUnauthorized, http.StatusTooManyRequests} {
		if got := mcpStatus(s, client.ID, i == 1); got != want {
			t.Errorf("request %d: got %d, want %d", i+1, got, want)
		}
	}
}

// A good agent token added to a URL that reads none leaves its address's limit
// in place.
func TestAnAgentTokenLiftsNoLimitElsewhere(t *testing.T) {
	for name, target := range map[string]string{
		"a client registration": "https://example.com/mcp/workspace/oauth2/register",
		// Served before the mux, whose route there would be CoreMCP.
		"a public file of the MCP host": "https://mcp.example.com/storage/skills/x",
	} {
		t.Run(name, func(t *testing.T) {
			s := start(t, Options{Config: map[string]string{
				"app":       "{domain: example.com, baseUrl: 'https://example.com'}",
				"ratelimit": "{enabled: true, maxPerIP: 2, maxPerUser: 100, window: 1h}",
			}})
			token, err := s.tokens.CreateMCPToken(b62(alice), "", b62(api), "access")
			s.must(err)
			for i, limited := range []bool{false, false, true} {
				w := httptest.NewRecorder()
				s.ServeHTTP(w, httptest.NewRequest(http.MethodPost, target+"?token="+token, strings.NewReader("{}")))
				if (w.Code == http.StatusTooManyRequests) != limited {
					t.Errorf("request %d: got %d, limited should be %v", i+1, w.Code, limited)
				}
			}
		})
	}
}

// Where the rate limiter limits nobody, nothing else limits an agent, so the
// flood guard goes on counting it.
func TestTheFloodGuardCountsAgentsWithoutTheRateLimiter(t *testing.T) {
	for name, limiter := range map[string]string{"off": "{enabled: false}", "with no window": "{enabled: true, maxPerIP: 100, maxPerUser: 100, window: 0s}"} {
		t.Run(name, func(t *testing.T) {
			s := start(t, Options{Config: map[string]string{"ratelimit": limiter, "ddos": "{enabled: true, maxRequestsPerSecond: 1, blockDuration: 1h}"}})
			token, err := s.tokens.CreateMCPToken(b62(alice), "", b62(987654321), "access")
			s.must(err)
			limited := false
			for range 50 {
				limited = limited || mcpStatus(s, token, false) == http.StatusTooManyRequests
			}
			if !limited {
				t.Error("50 requests of an agent at once: none was blocked")
			}
		})
	}
}

// CoreMCP answers on every free path of its own host, so a supervisor token is
// an agent's on each, and its address keeps its limit.
func TestASupervisorAgentIsLimitedOnEveryPathOfItsHost(t *testing.T) {
	s := start(t, Options{Config: map[string]string{
		"app":       "{domain: example.com, baseUrl: 'https://example.com'}",
		"ratelimit": "{enabled: true, maxPerIP: 1, maxPerUser: 100, maxPerAgent: 3, window: 1h}",
	}})
	token, err := s.tokens.CreateSupervisorToken(b62(alice), "", auth.SupervisorResource, "access")
	s.must(err)
	for i, step := range []struct {
		path    string
		limited bool
	}{{"/mcp", false}, {"/mcp/", false}, {"/any", false}, {"/mcp/", true}} {
		r := httptest.NewRequest(http.MethodPost, "https://mcp.example.com"+step.path, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		want := http.StatusOK
		if step.limited {
			want = http.StatusTooManyRequests
		}
		if w.Code != want {
			t.Errorf("request %d to %s: got %d %s, want %d", i+1, step.path, w.Code, w.Body, want)
		}
	}
}
