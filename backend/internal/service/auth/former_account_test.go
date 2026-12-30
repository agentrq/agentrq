// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import (
	"context"
	"errors"
	"testing"

	"github.com/golang-jwt/jwt/v5"
)

// Every kind of token minted for an account's former id is its account's
// now; one of any other id, forged, for another use or of a deleted account
// is what it was.
func TestATokenOfAFormerIDIsItsAccountsNow(t *testing.T) {
	const former, now, other = "0ZzhYQG2qtl", "00000000001", "0ZzhYQG2qtm"
	var deleted string
	s := NewTokenService(TokenConfig{
		APISecret: "api", MCPSecret: "mcp",
		CurrentAccount: func(id string) string {
			if id == former {
				return now
			}
			return id
		},
		AccountDeleted: func(id string) bool { return id == deleted },
	})
	plain := NewTokenService(TokenConfig{APISecret: "api", MCPSecret: "mcp"})
	forger := NewTokenService(TokenConfig{APISecret: "not it", MCPSecret: "nor this"})
	subject := func(c *Claims, err error) (string, error) {
		if err != nil {
			return "", err
		}
		return c.Subject, nil
	}
	any := func(token string) (string, error) { return subject(s.ValidateToken(token)) }
	session := func(token string) (string, error) { return subject(s.ValidateSessionToken(token)) }
	refresh := func(token string) (string, error) { return subject(s.ValidateRefreshToken(token)) }
	const ws = "0nQ9o4kLKD7"

	for name, k := range map[string]struct {
		mint func(s TokenService, user string) (string, error)
		read func(token string) (string, error)
		// misused reads it as another kind.
		misused func(token string) (string, error)
	}{
		"session":          {func(s TokenService, u string) (string, error) { return s.CreateToken(u, u, "e", "n", "") }, session, refresh},
		"session refresh":  {func(s TokenService, u string) (string, error) { return s.CreateRefreshToken(u) }, refresh, session},
		"workspace":        {func(s TokenService, u string) (string, error) { return s.CreateMCPToken(u, "", ws, "access") }, any, session},
		"workspace client": {func(s TokenService, u string) (string, error) { return s.CreateMCPToken(u, "", ws, "refresh") }, any, session},
		"supervisor": {func(s TokenService, u string) (string, error) {
			return s.CreateSupervisorToken(u, "", SupervisorResource, "access")
		}, any, session},
		"supervisor launch":  {func(s TokenService, u string) (string, error) { return s.CreateSupervisorLaunchToken(u, "", ws, 0) }, any, session},
		"authorization code": {func(s TokenService, u string) (string, error) { return s.CreateOAuthCodeToken(u, "", ws, "c") }, any, session},
		"terminal ticket": {func(s TokenService, u string) (string, error) { return s.CreateTerminalTicket(u, u, "7") },
			func(token string) (string, error) { return subject(s.ValidateTerminalTicket(token, "7")) },
			func(token string) (string, error) { return subject(s.ValidateTerminalTicket(token, "8")) }},
		"browser ticket": {func(s TokenService, u string) (string, error) { return s.CreateBrowserTicket(u, u) },
			func(token string) (string, error) { return subject(s.ValidateBrowserTicket(token)) }, session},
	} {
		t.Run(name, func(t *testing.T) {
			mint := func(s TokenService, user string) string {
				t.Helper()
				token, err := k.mint(s, user)
				if err != nil {
					t.Fatal(err)
				}
				return token
			}
			for user, want := range map[string]string{former: now, now: now, other: other} {
				if got, err := k.read(mint(plain, user)); err != nil || got != want {
					t.Errorf("a token of %s is %q's, %v; want %s's", user, got, err, want)
				}
			}
			if got, err := k.read(mint(forger, former)); err == nil {
				t.Errorf("a forged one is %q's", got)
			}
			if got, err := k.misused(mint(plain, former)); err == nil {
				t.Errorf("read as another kind it is %q's", got)
			}
			// Deleted under its id now, which only the mapped subject names.
			deleted = now
			defer func() { deleted = "" }()
			if got, err := k.read(mint(plain, former)); err == nil {
				t.Errorf("a deleted account's is %q's", got)
			}
		})
	}
}

func TestAConsentOfAFormerIDIsItsAccountsNow(t *testing.T) {
	const former, now = "0ZzhYQG2qtl", "00000000001"
	s := NewTokenService(TokenConfig{APISecret: "api", MCPSecret: "mcp", CurrentAccount: func(id string) string {
		if id == former {
			return now
		}
		return id
	}})
	consent := OAuthConsent{Resource: "r", ClientID: "c", RedirectURI: "u", State: "s"}
	token, err := s.CreateOAuthConsentToken(former, consent)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ValidateOAuthConsentToken(token, now, consent); err != nil {
		t.Errorf("the account's own consent: %v", err)
	}
	for _, user := range []string{former, "0ZzhYQG2qtm"} {
		if err := s.ValidateOAuthConsentToken(token, user, consent); err == nil {
			t.Errorf("approved by %s", user)
		}
	}
}

func TestAnMCPSessionOfAFormerIDIsItsAccountsNow(t *testing.T) {
	const former, now, ws = "0ZzhYQG2qtl", "00000000001", "0nQ9o4kLKD7"
	ctx := context.Background()
	s := NewTokenService(TokenConfig{APISecret: "api", MCPSecret: "mcp", CurrentAccount: func(id string) string {
		if id == former {
			return now
		}
		return id
	}})
	id, err := s.CreateMCPSessionToken(ctx, former, ws, MCPSession{ClientName: "claude-code"})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.ValidateMCPSessionToken(ctx, id, now, ws); err != nil || got.ClientName != "claude-code" {
		t.Errorf("the account's own session: %+v, %v", got, err)
	}
	if _, err := s.ValidateMCPSessionToken(ctx, id, "0ZzhYQG2qtm", ws); !errors.Is(err, jwt.ErrTokenInvalidSubject) {
		t.Errorf("another account's: %v", err)
	}
	if _, err := s.ValidateMCPSessionToken(ctx, id, now, "0nQ9o4kLKD8"); err == nil {
		t.Error("it opened another workspace")
	}
}
