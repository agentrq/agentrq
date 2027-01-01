// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package ddos

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/callingagent"
	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/clientip"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/mustafaturan/monoflake"
)

func serve(h http.Handler, remote string, headers map[string]string) int {
	r := httptest.NewRequest(http.MethodGet, "/mcp/workspace", nil)
	r.RemoteAddr = remote
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code
}

func newHandler(max int) http.Handler {
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	return New(true, max, time.Minute)(ok)
}

func TestBlocksAPeerOverTheRate(t *testing.T) {
	h := newHandler(3)
	for i := 0; i < 3; i++ {
		if code := serve(h, "203.0.113.7:4000", nil); code != http.StatusOK {
			t.Fatalf("request %d: got %d, want 200", i+1, code)
		}
	}
	if code := serve(h, "203.0.113.7:4000", nil); code != http.StatusTooManyRequests {
		t.Fatalf("request over the rate: got %d, want 429", code)
	}
	if code := serve(h, "203.0.113.7:4001", nil); code != http.StatusTooManyRequests {
		t.Fatalf("same peer, new port, while blocked: got %d, want 429", code)
	}
}

// A client on the open internet writes X-Forwarded-For itself. Varying it must
// not give each request a fresh bucket, or the limit never applies.
func TestSpoofedForwardedForDoesNotEscapeTheLimit(t *testing.T) {
	h := newHandler(3)
	blocked := 0
	for i := 0; i < 20; i++ {
		xff := map[string]string{"X-Forwarded-For": fmt.Sprintf("198.51.100.%d", i)}
		if serve(h, "203.0.113.7:4000", xff) == http.StatusTooManyRequests {
			blocked++
		}
	}
	if blocked == 0 {
		t.Fatal("20 requests from one public peer in a second, each with a new X-Forwarded-For: none was blocked")
	}
}

func TestSpoofedRealIPDoesNotEscapeTheLimit(t *testing.T) {
	h := newHandler(3)
	blocked := 0
	for i := 0; i < 20; i++ {
		xri := map[string]string{"X-Real-IP": fmt.Sprintf("198.51.100.%d", i)}
		if serve(h, "203.0.113.7:4000", xri) == http.StatusTooManyRequests {
			blocked++
		}
	}
	if blocked == 0 {
		t.Fatal("20 requests from one public peer in a second, each with a new X-Real-IP: none was blocked")
	}
}

// Spoofing works the other way too: naming somebody else's address must not
// get that address blocked.
func TestSpoofedForwardedForCannotBlockSomebodyElse(t *testing.T) {
	h := newHandler(3)
	victim := "192.0.2.10"
	for i := 0; i < 10; i++ {
		serve(h, "203.0.113.7:4000", map[string]string{"X-Forwarded-For": victim})
	}
	if code := serve(h, victim+":5000", nil); code != http.StatusOK {
		t.Fatalf("victim's own first request after an attacker named it: got %d, want 200", code)
	}
}

// Behind the deployment's own proxy every request arrives from one peer; the
// X-Real-IP it sets, believed because the operator trusts it, keeps its
// clients apart.
func TestATrustedProxysClientsAreCountedApart(t *testing.T) {
	clients, err := clientip.New("10.0.0.5", "X-Real-IP")
	if err != nil {
		t.Fatal(err)
	}
	h := clients.Middleware(newHandler(3))
	for i := 0; i < 20; i++ {
		xri := map[string]string{"X-Real-IP": fmt.Sprintf("198.51.100.%d", i)}
		if code := serve(h, "10.0.0.5:4000", xri); code != http.StatusOK {
			t.Fatalf("client %d behind the proxy: got %d, want 200", i, code)
		}
	}
}

func TestDisabledPassesEverythingThrough(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	h := New(false, 1, time.Minute)(ok)
	for i := 0; i < 5; i++ {
		if code := serve(h, "203.0.113.7:4000", nil); code != http.StatusOK {
			t.Fatalf("request %d with protection off: got %d, want 200", i+1, code)
		}
	}
}

// The rate is per second: a peer that stayed under it is counted afresh in the
// next second rather than accumulating towards a block.
func TestCountResetsEachSecond(t *testing.T) {
	h := newHandler(1)
	if code := serve(h, "203.0.113.7:4000", nil); code != http.StatusOK {
		t.Fatalf("first request: got %d, want 200", code)
	}

	// The window is one second of wall-clock time, so the clock has to move past it.
	time.Sleep(1100 * time.Millisecond)

	if code := serve(h, "203.0.113.7:4000", nil); code != http.StatusOK {
		t.Fatalf("first request of the next second: got %d, want 200", code)
	}
}

// A blocked peer is told how long the block lasts, so a well-behaved client
// waits it out instead of retrying into it.
func TestTellsABlockedPeerWhenToRetry(t *testing.T) {
	h := New(true, 1, 90*time.Second)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	call := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = "203.0.113.7:4000"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := call(); w.Header().Get("Retry-After") != "" {
		t.Fatalf("an allowed request should carry no Retry-After, got %q", w.Header().Get("Retry-After"))
	}
	if got := call().Header().Get("Retry-After"); got != "90" {
		t.Fatalf("the request that trips the block: Retry-After %q, want 90", got)
	}
	got := call().Header().Get("Retry-After")
	if got != "90" && got != "89" {
		t.Fatalf("a request while blocked: Retry-After %q, want the rest of the block", got)
	}
}

func TestRetryAfterRoundsUpToAWholeSecond(t *testing.T) {
	for d, want := range map[time.Duration]string{
		1500 * time.Millisecond: "2",
		time.Millisecond:        "1",
		0:                       "1",
		-time.Second:            "1",
	} {
		if got := retryAfter(d); got != want {
			t.Errorf("retryAfter(%v) = %q, want %q", d, got, want)
		}
	}
}

// Agents of one machine may all start in the same second: each with a valid
// token is counted on its own, so they neither get their address blocked nor
// wait out its block. One that goes over by itself is blocked alone.
func TestAgentsAreCountedEachOnTheirOwn(t *testing.T) {
	tokens := auth.NewTokenService(auth.TokenConfig{APISecret: "api", MCPSecret: "mcp"})
	route := func(*http.Request) string { return "/mcp/workspace" }
	h := callingagent.Middleware(tokens, route, nil)(newHandler(3))
	agent := func(workspace int64, suffix string) map[string]string {
		token, err := tokens.CreateMCPToken(monoflake.ID(1).String(), "", monoflake.ID(workspace).String(), "access")
		if err != nil {
			t.Fatal(err)
		}
		return map[string]string{"Authorization": "Bearer " + token + suffix}
	}
	send := func(name string, headers map[string]string, want int) {
		t.Helper()
		if code := serve(h, "203.0.113.7:4000", headers); code != want {
			t.Errorf("%s: got %d, want %d", name, code, want)
		}
	}
	for workspace := range int64(20) {
		send("one of 20 agents", agent(workspace+1, ""), http.StatusOK)
	}
	for range 3 {
		send("a made-up token", agent(1, "x"), http.StatusOK)
	}
	send("a made-up token over the rate", agent(1, "x"), http.StatusTooManyRequests)
	send("a browser while blocked", nil, http.StatusTooManyRequests)
	for range 2 {
		send("an agent while its address is blocked", agent(1, ""), http.StatusOK)
	}
	send("the agent over the rate", agent(1, ""), http.StatusTooManyRequests)
	send("another agent beside it", agent(2, ""), http.StatusOK)

	r := httptest.NewRequest(http.MethodPost, "/mcp/workspace", nil)
	r.Header.Set("Authorization", agent(1, "")["Authorization"])
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if want := "Too many requests from this agent. Nothing was done. Wait 60 seconds, then send the same call again."; w.Code != http.StatusTooManyRequests || !strings.Contains(w.Body.String(), want) {
		t.Errorf("the blocked agent is told %d %s", w.Code, w.Body)
	}
}
