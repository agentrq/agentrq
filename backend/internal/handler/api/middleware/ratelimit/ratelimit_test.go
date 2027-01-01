// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package ratelimit

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/callingagent"
	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/clientip"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/mustafaturan/monoflake"
)

// Ids as AgentRQ spells them: a token's workspace is read only from one.
var (
	alice = monoflake.ID(101).String()
	bob   = monoflake.ID(102).String()
	api   = monoflake.ID(201).String()
	web   = monoflake.ID(202).String()
)

var tokenSvc = auth.NewTokenService(auth.TokenConfig{APISecret: "api", MCPSecret: "mcp", Members: unasked{}})

// unasked is the add-on that knows an account's members. The limiter runs on
// every request, so it never asks it.
type unasked struct{}

func (unasked) Check(context.Context, string, string) error { panic("the limiter asked an add-on") }

func (unasked) Gone(context.Context, string, string) <-chan struct{} {
	panic("the limiter asked an add-on")
}

func must(token string, err error) string {
	if err != nil {
		panic(err)
	}
	return token
}

// agent are the headers of user's agent in workspace.
func agent(user, workspace string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + must(tokenSvc.CreateMCPToken(user, "", workspace, "access"))}
}

// browser are the headers of user's browser.
func browser(user string) map[string]string {
	return map[string]string{"Cookie": "at=" + must(tokenSvc.CreateToken(user, user, "", "", ""))}
}

// mux knows the one endpoint these tests send agents to.
var mux = http.NewServeMux()

func init() { mux.Handle("/mcp/workspace", http.NotFoundHandler()) }

func handler(enabled bool, limits Limits, next http.HandlerFunc) http.Handler {
	return callingagent.Middleware(tokenSvc, mux, nil)(New(enabled, limits, tokenSvc, auth.NewAuthenticator(tokenSvc))(next))
}

func answersOK(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }

func limited(limits Limits) http.Handler {
	if limits.Window == 0 {
		limits.Window = time.Minute
	}
	return handler(true, limits, answersOK)
}

func newHandler(perIP, perUser int) http.Handler {
	return limited(Limits{PerIP: perIP, PerUser: perUser})
}

func serve(h http.Handler, remote string, headers map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, "/mcp/workspace", nil)
	r.RemoteAddr = remote
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestLimitsAnAnonymousPeer(t *testing.T) {
	h := newHandler(2, 100)
	for i := 0; i < 2; i++ {
		if w := serve(h, "203.0.113.7:4000", nil); w.Code != http.StatusOK {
			t.Fatalf("request %d: got %d", i+1, w.Code)
		}
	}
	if w := serve(h, "203.0.113.7:4000", nil); w.Code != http.StatusTooManyRequests {
		t.Fatalf("third request: got %d, want 429", w.Code)
	}
}

func TestLimitsAUserAcrossAddresses(t *testing.T) {
	h := newHandler(100, 2)
	bearer := browser(alice)
	for i := 0; i < 2; i++ {
		if w := serve(h, fmt.Sprintf("203.0.113.%d:4000", i), bearer); w.Code != http.StatusOK {
			t.Fatalf("request %d: got %d", i+1, w.Code)
		}
	}
	if w := serve(h, "203.0.113.99:4000", bearer); w.Code != http.StatusTooManyRequests {
		t.Fatalf("third request as alice: got %d, want 429", w.Code)
	}
}

func TestRemainingHeaderCountsDown(t *testing.T) {
	h := newHandler(5, 100)
	for want := 4; want >= 0; want-- {
		w := serve(h, "203.0.113.7:4000", nil)
		if got := w.Header().Get("X-RateLimit-Remaining"); got != fmt.Sprint(want) {
			t.Fatalf("X-RateLimit-Remaining = %q, want %d", got, want)
		}
	}
}

// An anonymous client writes X-Forwarded-For itself; a new value per request
// must not reset its quota.
func TestSpoofedForwardedForDoesNotEscapeTheIPLimit(t *testing.T) {
	h := newHandler(2, 100)
	limited := 0
	for i := 0; i < 20; i++ {
		xff := map[string]string{"X-Forwarded-For": fmt.Sprintf("198.51.100.%d", i)}
		if serve(h, "203.0.113.7:4000", xff).Code == http.StatusTooManyRequests {
			limited++
		}
	}
	if limited == 0 {
		t.Fatal("20 anonymous requests from one public peer, each with a new X-Forwarded-For: none was limited")
	}
}

func TestSpoofedForwardedForCannotExhaustSomebodyElsesQuota(t *testing.T) {
	h := newHandler(2, 100)
	victim := "192.0.2.10"
	for i := 0; i < 10; i++ {
		serve(h, "203.0.113.7:4000", map[string]string{"X-Forwarded-For": victim})
	}
	if w := serve(h, victim+":5000", nil); w.Code != http.StatusOK {
		t.Fatalf("victim's first request after an attacker named it: got %d, want 200", w.Code)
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
	h := clients.Middleware(newHandler(2, 100))
	for i := 0; i < 20; i++ {
		xri := map[string]string{"X-Real-IP": fmt.Sprintf("198.51.100.%d", i)}
		if w := serve(h, "10.0.0.5:4000", xri); w.Code != http.StatusOK {
			t.Fatalf("client %d behind the proxy: got %d, want 200", i, w.Code)
		}
	}
}

func TestDisabledPassesEverythingThrough(t *testing.T) {
	h := handler(false, Limits{PerIP: 1, PerUser: 1, Window: time.Minute}, answersOK)
	for i := 0; i < 5; i++ {
		w := serve(h, "203.0.113.7:4000", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("request %d with the limiter off: got %d, want 200", i+1, w.Code)
		}
		if got := w.Header().Get("X-RateLimit-Limit"); got != "" {
			t.Fatalf("a disabled limiter set X-RateLimit-Limit = %q", got)
		}
	}
}

// A signed-in person is counted wherever their browser is.
func TestCountsAUserFromTheCookie(t *testing.T) {
	h := newHandler(100, 1)
	w := serve(h, "203.0.113.1:4000", browser(bob))
	if w.Code != http.StatusOK || w.Header().Get("X-RateLimit-Limit-User") != "1" || w.Header().Get("X-RateLimit-Limit") != "1" {
		t.Fatalf("bob's first request: got %d, headers %v", w.Code, w.Header())
	}
	if w := serve(h, "203.0.113.3:4000", browser(bob)); w.Code != http.StatusTooManyRequests || !strings.Contains(w.Body.String(), `"user ratelimited"`) {
		t.Fatalf("bob's second request: got %d %s, want 429", w.Code, w.Body)
	}
	// Refused for bob, it used up nothing of the address's.
	if w := serve(h, "203.0.113.3:4000", nil); w.Header().Get("X-RateLimit-Remaining-IP") != "99" {
		t.Fatalf("the address has %q left, want 99", w.Header().Get("X-RateLimit-Remaining-IP"))
	}
}

// Once the window has passed, both the peer's and the user's counts start over.
func TestQuotaResetsAfterTheWindow(t *testing.T) {
	const window = 20 * time.Millisecond
	bearer := browser(alice)

	// One peer, so the peer's count is what limits.
	h := limited(Limits{PerIP: 1, PerUser: 100, Window: window})
	if w := serve(h, "203.0.113.7:4000", nil); w.Code != http.StatusOK {
		t.Fatalf("peer's first request: got %d", w.Code)
	}
	if w := serve(h, "203.0.113.7:4000", nil); w.Code != http.StatusTooManyRequests {
		t.Fatalf("peer's second request in the window: got %d, want 429", w.Code)
	}

	// One user from many peers, so the user's count is what limits.
	u := limited(Limits{PerIP: 100, PerUser: 1, Window: window})
	if w := serve(u, "203.0.113.8:4000", bearer); w.Code != http.StatusOK {
		t.Fatalf("user's first request: got %d", w.Code)
	}
	if w := serve(u, "203.0.113.9:4000", bearer); w.Code != http.StatusTooManyRequests {
		t.Fatalf("user's second request in the window: got %d, want 429", w.Code)
	}

	// The window is wall-clock time, so the clock has to move past it.
	time.Sleep(2 * window)

	if w := serve(h, "203.0.113.7:4000", nil); w.Code != http.StatusOK {
		t.Fatalf("peer's first request of the next window: got %d, want 200", w.Code)
	}
	if w := serve(u, "203.0.113.8:4000", bearer); w.Code != http.StatusOK {
		t.Fatalf("user's first request of the next window: got %d, want 200", w.Code)
	}
}

// A limited client is told when its window resets, whether it hit the
// address's limit or the user's.
func TestTellsALimitedClientWhenToRetry(t *testing.T) {
	inWindow := func(v string) bool {
		n, err := strconv.Atoi(v)
		return err == nil && n >= 59 && n <= 60
	}

	h := newHandler(1, 100)
	if w := serve(h, "203.0.113.7:4000", nil); w.Header().Get("Retry-After") != "" {
		t.Fatalf("an allowed request should carry no Retry-After, got %q", w.Header().Get("Retry-After"))
	}
	if got := serve(h, "203.0.113.7:4000", nil).Header().Get("Retry-After"); !inWindow(got) {
		t.Fatalf("address limit: Retry-After %q, want the rest of the minute", got)
	}

	u := newHandler(100, 1)
	bearer := browser(alice)
	serve(u, "203.0.113.8:4000", bearer)
	if got := serve(u, "203.0.113.9:4000", bearer).Header().Get("Retry-After"); !inWindow(got) {
		t.Fatalf("user limit: Retry-After %q, want the rest of the minute", got)
	}
}

func TestRetryAfterRoundsUpToAWholeSecond(t *testing.T) {
	for d, want := range map[time.Duration]string{
		1500 * time.Millisecond: "2",
		0:                       "1",
	} {
		if got := retryAfter(d); got != want {
			t.Errorf("retryAfter(%v) = %q, want %q", d, got, want)
		}
	}
}

const home = "203.0.113.7:4000"

// expect sends each request in turn from one address.
func expect(t *testing.T, h http.Handler, steps ...step) {
	t.Helper()
	for i, s := range steps {
		if w := serve(h, home, s.headers); w.Code != s.want {
			t.Errorf("request %d, %s: got %d, want %d", i+1, s.name, w.Code, s.want)
		}
	}
}

type step struct {
	name    string
	headers map[string]string
	want    int
}

// A busy agent stops itself, and neither the person's other agents nor their
// browser beside it.
func TestEachAgentHasALimitOfItsOwn(t *testing.T) {
	expect(t, limited(Limits{PerIP: 100, PerUser: 1, PerUserAgents: 100}),
		step{"alice's agent in api", agent(alice, api), http.StatusOK},
		step{"the same agent again", agent(alice, api), http.StatusTooManyRequests},
		step{"her agent in web", agent(alice, web), http.StatusOK},
		step{"her browser", browser(alice), http.StatusOK},
		step{"her browser again", browser(alice), http.StatusTooManyRequests},
	)
}

// Making more workspaces gets nobody past the limit for all their agents, and
// what an agent's own limit refuses does not count towards it.
func TestAllAgentsOfAPersonShareALimit(t *testing.T) {
	third := monoflake.ID(203).String()
	expect(t, limited(Limits{PerIP: 100, PerUser: 100, PerAgent: 1, PerUserAgents: 2}),
		step{"alice's agent in api", agent(alice, api), http.StatusOK},
		step{"the same agent again", agent(alice, api), http.StatusTooManyRequests},
		step{"her agent in web", agent(alice, web), http.StatusOK},
		step{"her third agent", agent(alice, third), http.StatusTooManyRequests},
		step{"bob's agent", agent(bob, third), http.StatusOK},
		step{"alice's browser", browser(alice), http.StatusOK},
	)
}

// Agents on one machine share its address, with each other and with a browser.
func TestAgentsUseUpNothingOfTheirAddress(t *testing.T) {
	h := newHandler(1, 100)
	for range 5 {
		w := serve(h, home, agent(alice, api))
		if w.Code != http.StatusOK || w.Header().Get("X-RateLimit-Limit-IP") != "" {
			t.Fatalf("an agent: got %d, address limit %q", w.Code, w.Header().Get("X-RateLimit-Limit-IP"))
		}
	}
	expect(t, h, step{"a browser beside them", browser(alice), http.StatusOK}, step{"a request with no token", nil, http.StatusTooManyRequests})
	expect(t, h, step{"an agent of an address past its limit", agent(alice, api), http.StatusOK})
}

// A teammate's agent is counted as theirs: in the same workspace it takes
// nothing of the owner's agent.
func TestAMembersAgentIsCountedAsTheMembers(t *testing.T) {
	bobs := map[string]string{"Authorization": "Bearer " + must(tokenSvc.CreateMCPToken(alice, auth.Member(bob), api, "access"))}
	expect(t, limited(Limits{PerIP: 100, PerUser: 1, PerUserAgents: 1}),
		step{"bob's agent for alice's account", bobs, http.StatusOK},
		step{"the same again", bobs, http.StatusTooManyRequests},
		step{"alice's agent in the same workspace", agent(alice, api), http.StatusOK},
		step{"bob's agent on his own account", agent(bob, web), http.StatusTooManyRequests},
	)
}

// Unset, the new limits follow the one per user, whatever a server set it to:
// no agent may send less than while it shared that one.
func TestUnsetAgentLimitsFollowTheUsers(t *testing.T) {
	for _, tc := range []struct{ set, want Limits }{
		{Limits{PerUser: 600}, Limits{PerUser: 600, PerAgent: 600, PerUserAgents: 3000}},
		{Limits{PerUser: 5000, PerAgent: 10}, Limits{PerUser: 5000, PerAgent: 10, PerUserAgents: 25000}},
		{Limits{PerUser: 600, PerAgent: 10000}, Limits{PerUser: 600, PerAgent: 10000, PerUserAgents: 10000}},
		{Limits{PerUser: 60, PerUserAgents: 60}, Limits{PerUser: 60, PerAgent: 60, PerUserAgents: 60}},
		{Limits{PerUser: 0}, Limits{}},
		{Limits{PerUser: math.MaxInt}, Limits{PerUser: math.MaxInt, PerAgent: math.MaxInt, PerUserAgents: math.MaxInt}},
	} {
		if got := tc.set.filled(); got != tc.want {
			t.Errorf("%+v filled is %+v, want %+v", tc.set, got, tc.want)
		}
	}
}

// Past either limit an agent is told what to do, before anything reads its
// request, whichever way it presents its token.
func TestARefusedAgentIsToldWhatToDoBeforeAnyWork(t *testing.T) {
	token := must(tokenSvc.CreateMCPToken(alice, "", api, "access"))
	for name, tc := range map[string]struct {
		limits Limits
		want   string
	}{
		"its own limit":        {Limits{PerIP: 100, PerUser: 100, PerAgent: 1}, "Too many requests from this agent. Nothing was done. Wait 60 seconds, then send the same call again."},
		"all agents' together": {Limits{PerIP: 100, PerUser: 100, PerUserAgents: 1}, "Too many requests from all of this person's agents together. Nothing was done. Wait 60 seconds, then send the same call again."},
	} {
		for way, target := range map[string]string{"header": "/mcp/workspace", "query": "/mcp/workspace?token=" + token} {
			t.Run(name+"/"+way, func(t *testing.T) {
				served := 0
				tc.limits.Window = time.Minute
				h := handler(true, tc.limits, func(w http.ResponseWriter, _ *http.Request) { served++ })
				send := func() (*httptest.ResponseRecorder, *strings.Reader) {
					body := strings.NewReader("{}")
					r := httptest.NewRequest(http.MethodPost, target, body)
					if way == "header" {
						r.Header.Set("Authorization", "Bearer "+token)
					}
					w := httptest.NewRecorder()
					h.ServeHTTP(w, r)
					return w, body
				}
				send()
				w, body := send()
				var got struct{ Error struct{ Message string } }
				if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
					t.Fatal(err)
				}
				if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "60" || got.Error.Message != tc.want {
					t.Errorf("got %d, Retry-After %q, %q", w.Code, w.Header().Get("Retry-After"), got.Error.Message)
				}
				if served != 1 || body.Len() != 2 {
					t.Errorf("served %d requests, want 1; %d bytes of the refused body unread, want 2", served, body.Len())
				}
			})
		}
	}
}

// An agent's headers show both of its limits, and first the one it meets first.
func TestAnAgentsHeadersShowTheTighterLimit(t *testing.T) {
	h := limited(Limits{PerIP: 100, PerUser: 100, PerAgent: 3, PerUserAgents: 4})
	serve(h, home, agent(alice, web))
	serve(h, home, agent(alice, web))
	got := serve(h, home, agent(alice, api)).Header()
	for name, want := range map[string]string{
		"X-RateLimit-Limit-Agent": "3", "X-RateLimit-Remaining-Agent": "2",
		"X-RateLimit-Limit-Agents": "4", "X-RateLimit-Remaining-Agents": "1",
		"X-RateLimit-Limit": "4", "X-RateLimit-Remaining": "1",
	} {
		if got.Get(name) != want {
			t.Errorf("%s is %q, want %s", name, got.Get(name), want)
		}
	}
}
