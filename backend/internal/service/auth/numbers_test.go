// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import (
	"context"
	"testing"
	"time"
)

// fixedNumbers is every account's number; raised is what Raised answers.
type fixedNumbers struct {
	n      *int64
	raised chan struct{}
}

func (f fixedNumbers) Of(string) int64                      { return *f.n }
func (f fixedNumbers) Raised(string, int64) <-chan struct{} { return f.raised }

// Once an account's number is raised, only the tokens a person was given and
// the agents launched since still open anything, and a server that knows no
// numbers takes none of the numbered ones.
func TestARaisedNumberEndsLaunchedTokens(t *testing.T) {
	var n int64
	numbers := fixedNumbers{n: &n, raised: make(chan struct{})}
	cfg := TokenConfig{APISecret: "s", MCPSecret: "s", Numbers: numbers}
	s := NewTokenService(cfg)
	cfg.Numbers = nil
	older := NewTokenService(cfg)

	mint := func(token string, err error) string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	before := map[string]string{
		"launched":            mint(s.CreateLaunchToken("u", "0inioPIhhbt", "ses", 0)),
		"launched supervisor": mint(s.CreateSupervisorLaunchToken("u", "", "0inioPIhhbt", 0)),
	}
	byHand := map[string]string{
		"a workspace's":         mint(s.CreateMCPToken("u", "", "0inioPIhhbt", "access")),
		"a supervisor's":        mint(s.CreateSupervisorToken("u", "", SupervisorResource, "access")),
		"an OAuth code":         mint(s.CreateOAuthCodeToken("u", "", "0inioPIhhbt", "challenge")),
		"the account's by name": mint(s.CreateMCPToken("u", "u", "0inioPIhhbt", "access")),
	}
	// A member's, from before tokens said who was given them: it ends with
	// their membership, not with the number.
	impl := s.(*tokenService)
	members, err := impl.AgentClaimsUnasked(mint(impl.signAgent(impl.mcpClaims("u", "0inioPIhhbt", "access", time.Hour), "bob")))
	if err != nil {
		t.Fatal(err)
	}
	holds := func(what string, token string, want bool) *Claims {
		t.Helper()
		claims, err := s.ValidateAgentToken(context.Background(), token)
		if (err == nil) != want {
			t.Errorf("%s: %v, want it to hold: %v", what, err, want)
		}
		return claims
	}
	for what, token := range before {
		claims := holds(what+" before", token, true)
		if s.MemberGone(context.Background(), claims) != (<-chan struct{})(numbers.raised) {
			t.Errorf("%s: an open connection would outlast it", what)
		}
	}
	for what, token := range byHand {
		if gone := s.MemberGone(context.Background(), holds(what, token, true)); gone != nil {
			t.Errorf("%s: its connection would end with the number", what)
		}
	}

	n = 1
	if impl.retired(members) {
		t.Error("a member's token ended with the number")
	}
	for what, token := range before {
		holds(what+" once raised", token, false)
		if _, err := s.AgentClaimsUnasked(token); err == nil {
			t.Errorf("%s: read though ended", what)
		}
	}
	for what, token := range byHand {
		holds(what+" once raised", token, true)
	}
	for what, token := range map[string]string{
		"launched since":            mint(s.CreateLaunchToken("u", "0inioPIhhbt", "ses", 1)),
		"launched supervisor since": mint(s.CreateSupervisorLaunchToken("u", "", "0inioPIhhbt", 1)),
	} {
		holds(what, token, true)
		if _, err := older.ValidateAgentToken(context.Background(), token); err != nil {
			t.Errorf("%s: a server with no numbers to hand refuses it: %v", what, err)
		}
		if _, err := s.ValidateToken(token); err == nil {
			t.Errorf("%s: a server from before the numbers would take it", what)
		}
	}
}
