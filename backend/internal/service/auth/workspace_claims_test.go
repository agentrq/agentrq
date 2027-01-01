// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/golang-jwt/jwt/v5"
	"github.com/mustafaturan/monoflake"
)

var (
	wsA = monoflake.ID(7).String()
	wsB = monoflake.ID(8).String()
)

// payload is a token's claims as they are on the wire.
func payload(t *testing.T, tok string, err error) jwt.MapClaims {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	claims := jwt.MapClaims{}
	if _, _, err := jwt.NewParser().ParseUnverified(tok, claims); err != nil {
		t.Fatal(err)
	}
	return claims
}

// Every token for a workspace names it in wid, and keeps the audience that
// instances on older code read.
func TestWorkspaceTokens_CarryWid(t *testing.T) {
	svc := sessionTokens()
	for name, tc := range map[string]struct {
		mint func() (string, error)
		aud  []any
	}{
		"access":  {func() (string, error) { return svc.CreateMCPToken("u", "", wsA, "access") }, []any{wsA, "access"}},
		"refresh": {func() (string, error) { return svc.CreateMCPToken("u", "", wsA, "refresh") }, []any{wsA, "refresh"}},
		"code":    {func() (string, error) { return svc.CreateOAuthCodeToken("u", "", wsA, "c") }, []any{wsA, "authorization_code"}},
		"launch":  {func() (string, error) { return svc.CreateSupervisorLaunchToken("u", "", wsA, 0) }, []any{"coremcp", "launch", "workspace:" + wsA}},
	} {
		t.Run(name, func(t *testing.T) {
			tok, err := tc.mint()
			wire := payload(t, tok, err)
			if wire["wid"] != wsA {
				t.Errorf("wid = %v, want %s", wire["wid"], wsA)
			}
			if _, ok := wire["rgn"]; ok {
				t.Errorf("rgn = %v without regions, want none", wire["rgn"])
			}
			if !reflect.DeepEqual(wire["aud"], tc.aud) {
				t.Errorf("aud = %v, want %v", wire["aud"], tc.aud)
			}
			claims, err := svc.ValidateToken(tok)
			if err != nil {
				t.Fatalf("refused: %v", err)
			}
			if ws, err := WorkspaceOf(claims); ws != wsA || err != nil {
				t.Errorf("WorkspaceOf = %q, %v", ws, err)
			}
		})
	}

	t.Run("session id", func(t *testing.T) {
		tok, err := svc.CreateMCPSessionToken(context.Background(), "u", wsA, MCPSession{})
		wire := payload(t, tok, err)
		if wire["wid"] != wsA || !reflect.DeepEqual(wire["aud"], []any{wsA}) {
			t.Errorf("wid %v, aud %v; want both %s", wire["wid"], wire["aud"], wsA)
		}
		if _, err := svc.ValidateMCPSessionToken(context.Background(), tok, "u", wsA); err != nil {
			t.Errorf("refused: %v", err)
		}
	})
}

// A token for no workspace has no wid, still validates, and names none.
func TestTokensForNoWorkspace_HaveNoWid(t *testing.T) {
	svc := sessionTokens()
	for name, mint := range map[string]func() (string, error){
		"supervisor access":    func() (string, error) { return svc.CreateSupervisorToken("u", "", SupervisorResource, "access") },
		"supervisor refresh":   func() (string, error) { return svc.CreateSupervisorToken("u", "", SupervisorResource, "refresh") },
		"read-only supervisor": func() (string, error) { return svc.CreateSupervisorToken("u", "", "coremcp:read", "access") },
		"supervisor code":      func() (string, error) { return svc.CreateOAuthCodeToken("u", "", SupervisorResource, "") },
		"no resource":          func() (string, error) { return svc.CreateMCPToken("u", "", "", "access") },
		"not an id":            func() (string, error) { return svc.CreateMCPToken("u", "", "not-an-id!", "access") },
		"zero id":              func() (string, error) { return svc.CreateMCPToken("u", "", monoflake.ID(0).String(), "access") },
		"overflowing id":       func() (string, error) { return svc.CreateMCPToken("u", "", monoflake.ID(-1).String(), "access") },
	} {
		t.Run(name, func(t *testing.T) {
			tok, err := mint()
			if wid, ok := payload(t, tok, err)["wid"]; ok {
				t.Errorf("wid = %v, want none", wid)
			}
			claims, err := svc.ValidateToken(tok)
			if err != nil {
				t.Fatalf("refused: %v", err)
			}
			if ws, err := WorkspaceOf(claims); ws != "" || !errors.Is(err, ErrNoWorkspace) {
				t.Errorf("WorkspaceOf = %q, %v; want ErrNoWorkspace", ws, err)
			}
		})
	}
	if _, err := WorkspaceOf(nil); !errors.Is(err, ErrNoWorkspace) {
		t.Errorf("WorkspaceOf(nil) = %v, want ErrNoWorkspace", err)
	}
}

// Tokens minted before wid existed keep working, read from their audience.
func TestOldTokens_NameTheirWorkspaceInTheAudience(t *testing.T) {
	svc := sessionTokens()
	for name, aud := range map[string]jwt.ClaimStrings{
		"access":       {wsA, "access"},
		"refresh":      {wsA, "refresh"},
		"code":         {wsA, "authorization_code"},
		"launch":       {SupervisorResource, SupervisorLaunchToken, "workspace:" + wsA},
		"marker first": {"access", wsA},
	} {
		tok := sign(t, svc.mcpSecret, Claims{RegisteredClaims: jwt.RegisteredClaims{Subject: "u", Audience: aud}})
		claims, err := svc.ValidateToken(tok)
		if err != nil {
			t.Errorf("%s: refused: %v", name, err)
			continue
		}
		if ws, err := WorkspaceOf(claims); ws != wsA || err != nil {
			t.Errorf("%s: WorkspaceOf = %q, %v; want %s", name, ws, err, wsA)
		}
	}

	session := sign(t, svc.sessionKey, mcpSessionClaims{RegisteredClaims: jwt.RegisteredClaims{Subject: "u", Audience: jwt.ClaimStrings{wsA}}})
	if _, err := svc.ValidateMCPSessionToken(context.Background(), session, "u", wsA); err != nil {
		t.Errorf("session id: refused: %v", err)
	}
}

// A validly signed token whose wid and audience disagree is refused.
func TestMismatchedWorkspace_IsRefused(t *testing.T) {
	svc := sessionTokens()
	wid := WorkspaceClaims{WorkspaceID: wsB}
	for name, aud := range map[string]jwt.ClaimStrings{
		"access":                {wsA, "access"},
		"refresh":               {wsA, "refresh"},
		"code":                  {wsA, "authorization_code"},
		"launch":                {SupervisorResource, SupervisorLaunchToken, "workspace:" + wsA},
		"no workspace in aud":   {"access"},
		"supervisor with a wid": {SupervisorResource, "access"},
	} {
		claims := Claims{RegisteredClaims: jwt.RegisteredClaims{Subject: "u", Audience: aud}, WorkspaceClaims: wid}
		if _, err := svc.ValidateToken(sign(t, svc.mcpSecret, claims)); !errors.Is(err, ErrWorkspaceMismatch) {
			t.Errorf("%s: ValidateToken = %v, want ErrWorkspaceMismatch", name, err)
		}
		if ws, err := WorkspaceOf(&claims); ws != "" || !errors.Is(err, ErrWorkspaceMismatch) {
			t.Errorf("%s: WorkspaceOf = %q, %v; want ErrWorkspaceMismatch", name, ws, err)
		}
	}

	session := sign(t, svc.sessionKey, mcpSessionClaims{
		RegisteredClaims: jwt.RegisteredClaims{Subject: "u", Audience: jwt.ClaimStrings{wsA}},
		WorkspaceClaims:  wid,
	})
	if _, err := svc.ValidateMCPSessionToken(context.Background(), session, "u", wsA); !errors.Is(err, ErrWorkspaceMismatch) {
		t.Errorf("session id: %v, want ErrWorkspaceMismatch", err)
	}
}

func TestRegionOf(t *testing.T) {
	svc := regionTokens(euRegion, "one")
	tok := sign(t, svc.mcpSecret, jwt.MapClaims{"sub": "u", "aud": []string{wsA, "access"}, "wid": wsA, "rgn": "eu"})
	claims, err := svc.ValidateToken(tok)
	if err != nil {
		t.Fatal(err)
	}
	if got := RegionOf(claims); got != "eu" {
		t.Errorf("RegionOf = %q, want eu", got)
	}
	if got := RegionOf(&Claims{}); got != "" {
		t.Errorf("RegionOf a token without rgn = %q", got)
	}
	if got := RegionOf(nil); got != "" {
		t.Errorf("RegionOf(nil) = %q", got)
	}
}

func sign(t *testing.T, key []byte, claims jwt.Claims) string {
	t.Helper()
	tok, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

// Two codes alike in all else, minted in the same second, are each redeemable.
func TestEveryAuthorizationCodeHasItsOwnID(t *testing.T) {
	svc := NewTokenService(TokenConfig{APISecret: "a", MCPSecret: "m"})
	seen := map[string]bool{"": true}
	for range 3 {
		code, err := svc.CreateOAuthCodeToken("u", "", wsA, "c")
		if err != nil {
			t.Fatal(err)
		}
		claims, err := svc.ValidateToken(code)
		if err != nil || seen[claims.ID] {
			t.Fatalf("a code's ID is %q (%v), want a new one", claims.ID, err)
		}
		seen[claims.ID] = true
	}
}
