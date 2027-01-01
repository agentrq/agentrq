// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package callingagent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/golang-jwt/jwt/v5"
	"github.com/mustafaturan/monoflake"
)

var (
	alice = monoflake.ID(101).String()
	bob   = monoflake.ID(102).String()
	api   = monoflake.ID(201).String()
)

// removed is the add-on for an account nobody may work on any more.
type removed struct{ asked int }

func (m *removed) Check(context.Context, string, string) error {
	m.asked++
	return auth.ErrAccountNotAllowed
}

func (m *removed) Gone(context.Context, string, string) <-chan struct{} { return nil }

// number is an account's that somebody has left once.
type number struct{}

func (number) Of(string) int64                      { return 1 }
func (number) Raised(string, int64) <-chan struct{} { return nil }

func service(mcpSecret string, members auth.Members) auth.TokenService {
	return auth.NewTokenService(auth.TokenConfig{APISecret: "api", MCPSecret: mcpSecret, Members: members, Numbers: number{}})
}

// routes are as the server registers them.
func routes() func(*http.Request) string {
	mux := http.NewServeMux()
	for _, pattern := range []string{"/", "/mcp", "/mcp/{workspaceID}", "/mcp/workspace", "/mcp/workspace/{$}", "/mcp/workspace/oauth2/register", "/mcp/workspace/oauth2/token", "/api/acp/v1", "/auth.md",
		"mcp.example.com/", "mcp.example.com/mcp/workspace", "mcp.example.com/mcp/{workspaceID}", "mcp.example.com/oauth2/register"} {
		mux.Handle(pattern, http.NotFoundHandler())
	}
	return func(r *http.Request) string {
		_, pattern := mux.Handler(r)
		return pattern
	}
}

// found is the agent the handlers behind Middleware are told of.
func found(tokens auth.TokenService, target, header string) (agent Agent, ok bool) {
	r := httptest.NewRequest(http.MethodPost, target, nil)
	if header != "" {
		r.Header.Set("Authorization", header)
	}
	Middleware(tokens, routes(), []string{"mcp.example.com"})(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { agent, ok = Of(r) })).ServeHTTP(httptest.NewRecorder(), r)
	return agent, ok
}

func minter(t *testing.T) func(string, error) string {
	return func(token string, err error) string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
}

func TestAnAgentsTokenNamesItsPersonAndWorkspace(t *testing.T) {
	s, mint := service("mcp", nil), minter(t)
	for name, tc := range map[string]struct {
		token string
		want  Agent
	}{
		"a workspace token":       {mint(s.CreateMCPToken(alice, "", api, "access")), Agent{alice, api}},
		"a launched agent's":      {mint(s.CreateLaunchToken(alice, api, 1)), Agent{alice, api}},
		"a member's":              {mint(s.CreateMCPToken(alice, auth.Member(bob), api, "access")), Agent{bob, api}},
		"a supervisor token":      {mint(s.CreateSupervisorToken(alice, "", auth.SupervisorResource, "access")), Agent{alice, ""}},
		"a read-only supervisor":  {mint(s.CreateSupervisorToken(alice, "", auth.SupervisorResourceReadOnly, "access")), Agent{alice, ""}},
		"a launched supervisor's": {mint(s.CreateSupervisorLaunchToken(alice, "", api, 1)), Agent{alice, api}},
	} {
		if got, ok := found(s, "/mcp", "Bearer "+tc.token); !ok || got != tc.want {
			t.Errorf("%s in the header: got %+v %v, want %+v", name, got, ok, tc.want)
		}
		if got, ok := found(s, "/mcp?token="+tc.token, ""); !ok || got != tc.want {
			t.Errorf("%s in the query: got %+v %v, want %+v", name, got, ok, tc.want)
		}
	}
}

// Whatever names no agent stays in the counts of its address. That includes
// what this server signed with the same key for another use: a client id is
// given to anybody who asks.
func TestAnyOtherTokenNamesNoAgent(t *testing.T) {
	s, mint := service("mcp", nil), minter(t)
	sign := func(expires time.Duration, subject string, audience ...string) string {
		claims := auth.Claims{RegisteredClaims: jwt.RegisteredClaims{Subject: subject, Audience: audience, ExpiresAt: jwt.NewNumericDate(time.Now().Add(expires))}, ByHand: true}
		return mint(jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte("mcp")))
	}
	if _, ok := found(s, "/mcp", "Bearer "+sign(time.Hour, alice, api, "access")); !ok {
		t.Fatal("the tokens signed here name no agent at all")
	}
	good := mint(s.CreateMCPToken(alice, "", api, "access"))
	none := jwt.NewWithClaims(jwt.SigningMethodNone, auth.Claims{RegisteredClaims: jwt.RegisteredClaims{Subject: alice, Audience: jwt.ClaimStrings{api, "access"}}})
	for name, token := range map[string]string{
		"made up":                    "made-up",
		"with its signature changed": good[:len(good)-4] + "AAAA",
		"unsigned":                   mint(none.SignedString(jwt.UnsafeAllowNoneSignatureType)),
		"another server's":           mint(service("other", nil).CreateMCPToken(alice, "", api, "access")),
		"expired":                    sign(-time.Minute, alice, api, "access"),
		"of nobody":                  sign(time.Hour, "", api, "access"),
		"for no workspace":           sign(time.Hour, alice, "access"),
		"too long":                   sign(time.Hour, strings.Repeat("a", maxToken), api, "access"),
		"an OAuth client's id":       mint(s.CreateClientRegistrationToken([]string{"https://example.com"}, "x")),
		"an OAuth consent":           mint(s.CreateOAuthConsentToken(alice, auth.OAuthConsent{Resource: api})),
		"an OAuth code":              mint(s.CreateOAuthCodeToken(alice, "", api, "")),
		"a refresh token":            mint(s.CreateMCPToken(alice, "", api, "refresh")),
		"a session":                  mint(s.CreateToken(alice, alice, "", "", "")),
		"ended by its number":        mint(s.CreateLaunchToken(alice, api, 0)),
	} {
		if got, ok := found(s, "/mcp", "Bearer "+token); ok {
			t.Errorf("a token %s in the header names %+v", name, got)
		}
		if got, ok := found(s, "/mcp?token="+token, ""); ok {
			t.Errorf("a token %s in the query names %+v", name, got)
		}
	}
	for name, header := range map[string]string{"no token": "", "no Bearer": good} {
		if got, ok := found(s, "/mcp?q=1", header); ok {
			t.Errorf("a request with %s names %+v", name, got)
		}
	}
	// The endpoints read the query first, so a good header beside it is not
	// what they judge.
	if got, ok := found(s, "/mcp?token=made-up", "Bearer "+good); ok {
		t.Errorf("a made-up token beside a good one names %+v", got)
	}
}

// A removed member's token has a good signature, and only an add-on knows it is
// worth nothing. It is not asked here, so their agent is limited as any other.
func TestARevokedTokenStillNamesItsAgent(t *testing.T) {
	members := &removed{}
	s := service("mcp", members)
	token := minter(t)(s.CreateMCPToken(alice, auth.Member(bob), api, "access"))
	if got, ok := found(s, "/mcp", "Bearer "+token); !ok || got != (Agent{bob, api}) {
		t.Errorf("got %+v %v", got, ok)
	}
	if members.asked != 0 {
		t.Errorf("the add-on was asked %d times", members.asked)
	}
	if _, err := s.ValidateAgentToken(context.Background(), token); err == nil {
		t.Error("the token is not revoked")
	}
}

// Only where an endpoint reads it does a token count for an agent: on any other
// URL it would lift its address's limit from what it has nothing to do with.
func TestATokenCountsOnlyWhereItIsRead(t *testing.T) {
	s := service("mcp", nil)
	token := minter(t)(s.CreateMCPToken(alice, "", api, "access"))
	for target, want := range map[string]bool{
		"http://app.example.com/mcp":                                true,
		"http://app.example.com/mcp/workspace":                      true,
		"http://app.example.com/mcp/workspace/":                     true,
		"http://app.example.com/api/acp/v1":                         true,
		"http://mcp.example.com/":                                   true,
		"http://mcp.example.com":                                    true,
		"http://mcp.example.com/mcp/":                               true,
		"http://mcp.example.com/mcp":                                true,
		"http://mcp.example.com/any/path":                           true,
		"http://mcp.example.com/mcp/0abc":                           false,
		"http://app.example.com/mcp/0abc":                           false,
		"http://mcp.example.com:8443/":                              true,
		"http://mcp.example.com/mcp/workspace":                      true,
		"http://mcp.example.com/oauth2/register":                    false,
		"http://app.example.com/":                                   false,
		"http://app.example.com/mcp/workspace/oauth2/register":      false,
		"http://app.example.com/mcp/workspace/oauth2/token":         false,
		"http://app.example.com/api/v1/auth/root":                   false,
		"http://app.example.com/storage/skills/x":                   false,
		"http://app.example.com/mcp?x=" + strings.Repeat("a", 8192): false,
	} {
		name := target[:min(len(target), 60)]
		if _, ok := found(s, target, "Bearer "+token); ok != want {
			t.Errorf("%s with the header: an agent %v, want %v", name, ok, want)
		}
		sep := "?"
		if strings.Contains(target, "?") {
			sep = "&"
		}
		// The ACP endpoint reads the header alone.
		if _, ok := found(s, target+sep+"token="+token, ""); ok != (want && !strings.Contains(target, "/acp/")) {
			t.Errorf("%s with the query: an agent %v, want %v", name, ok, want)
		}
	}
}

func TestTheACPEndpointReadsOnlyTheHeader(t *testing.T) {
	s := service("mcp", nil)
	token := minter(t)(s.CreateMCPToken(alice, "", api, "access"))
	if _, ok := found(s, "/api/acp/v1?token=made-up", "Bearer "+token); !ok {
		t.Error("a token in the query hides the header's")
	}
	if _, ok := found(s, "/api/acp/v1?token="+token, "Bearer made-up"); ok {
		t.Error("a token the endpoint does not read counts for an agent")
	}
}

func TestWhatAThrottleSaysAndCountsAnAgentAs(t *testing.T) {
	if got, want := Refusal("this agent", "7"), "Too many requests from this agent. Nothing was done. Wait 7 seconds, then send the same call again."; got != want {
		t.Errorf("an agent is told %q, want %q", got, want)
	}
	// Teammates' agents may share a workspace, and one person has several.
	keys := map[string]bool{Agent{alice, api}.Key(): true, Agent{bob, api}.Key(): true, Agent{alice, ""}.Key(): true}
	if len(keys) != 3 {
		t.Errorf("three agents are counted as %v", keys)
	}
}

func BenchmarkMiddleware(b *testing.B) {
	s := service("mcp", nil)
	good, err := s.CreateMCPToken(alice, "", api, "access")
	if err != nil {
		b.Fatal(err)
	}
	for name, token := range map[string]string{"good": good, "forged": good[:len(good)-4] + "AAAA", "longest": good + strings.Repeat("A", maxToken-len(good))} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			h := Middleware(s, routes(), nil)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
			r := httptest.NewRequest(http.MethodPost, "/mcp", nil)
			r.Header.Set("Authorization", "Bearer "+token)
			w := httptest.NewRecorder()
			for b.Loop() {
				h.ServeHTTP(w, r)
			}
		})
	}
}
