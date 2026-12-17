// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func urlsAt(prefix string) RegionURLs {
	return RegionURLs{App: "https://" + prefix + "app.x", CoreMCP: "https://" + prefix + "mcp.x/mcp", WorkspaceMCP: "https://" + prefix + "mcp.x/mcp/workspace"}
}

var (
	usRegion = Region{ID: "us", Home: true, Others: map[string]RegionURLs{"eu": urlsAt("eu.")}}
	euRegion = Region{ID: "eu", Others: map[string]RegionURLs{"us": urlsAt("us."), "": urlsAt("")}}
)

func regionTokens(r Region, secret string) *tokenService {
	return NewTokenService(TokenConfig{APISecret: secret + "-api", MCPSecret: secret + "-mcp", Region: r}).(*tokenService)
}

// tokenKind is one kind of token: how it is minted, read, and the URL of the
// us region that a refusal names for it.
type tokenKind struct {
	mint func(*tokenService) (string, error)
	read func(*tokenService, string) (*Claims, error)
	url  string
}

func mcpRead(s *tokenService, tok string) (*Claims, error) { return s.ValidateToken(tok) }

var tokenKinds = map[string]tokenKind{
	"workspace access":  {func(s *tokenService) (string, error) { return s.CreateMCPToken("u", wsA, "access") }, mcpRead, urlsAt("us.").WorkspaceMCP},
	"workspace refresh": {func(s *tokenService) (string, error) { return s.CreateMCPToken("u", wsA, "refresh") }, mcpRead, urlsAt("us.").WorkspaceMCP},
	"workspace code":    {func(s *tokenService) (string, error) { return s.CreateOAuthCodeToken("u", wsA, "c") }, mcpRead, urlsAt("us.").WorkspaceMCP},
	"supervisor access": {func(s *tokenService) (string, error) {
		return s.CreateSupervisorToken("u", SupervisorResource, "access")
	}, mcpRead, urlsAt("us.").CoreMCP},
	"supervisor refresh": {func(s *tokenService) (string, error) {
		return s.CreateSupervisorToken("u", SupervisorResource, "refresh")
	}, mcpRead, urlsAt("us.").CoreMCP},
	"read-only code": {func(s *tokenService) (string, error) {
		return s.CreateOAuthCodeToken("u", SupervisorResourceReadOnly, "c")
	}, mcpRead, urlsAt("us.").CoreMCP},
	"supervisor launch": {func(s *tokenService) (string, error) { return s.CreateSupervisorLaunchToken("u", wsA) }, mcpRead, urlsAt("us.").CoreMCP},
	"session":           {func(s *tokenService) (string, error) { return s.CreateToken("u", "", "", "") }, func(s *tokenService, tok string) (*Claims, error) { return s.ValidateSessionToken(tok) }, urlsAt("us.").App},
	"session refresh":   {func(s *tokenService) (string, error) { return s.CreateRefreshToken("u") }, func(s *tokenService, tok string) (*Claims, error) { return s.ValidateRefreshToken(tok) }, urlsAt("us.").App},
	"terminal ticket":   {func(s *tokenService) (string, error) { return s.CreateTerminalTicket("u", "9") }, func(s *tokenService, tok string) (*Claims, error) { return s.ValidateTerminalTicket(tok, "9") }, urlsAt("us.").App},
	"browser ticket":    {func(s *tokenService) (string, error) { return s.CreateBrowserTicket("u") }, func(s *tokenService, tok string) (*Claims, error) { return s.ValidateBrowserTicket(tok) }, urlsAt("us.").App},
}

func wantRefused(t *testing.T, err error, says ...string) {
	t.Helper()
	if !errors.Is(err, ErrOtherRegion) {
		t.Fatalf("err = %v, want ErrOtherRegion", err)
	}
	for _, s := range says {
		if !strings.HasSuffix(err.Error(), s) {
			t.Errorf("err = %q, want it to end %q", err, s)
		}
	}
}

// Regions may share their keys or not: a token works in neither case outside
// its own, and the refusal names where it does.
func TestATokenWorksOnlyInItsRegion(t *testing.T) {
	us := regionTokens(usRegion, "one")
	none := regionTokens(Region{}, "one")
	for name, k := range tokenKinds {
		t.Run(name, func(t *testing.T) {
			tok, err := k.mint(us)
			if rgn := payload(t, tok, err)["rgn"]; rgn != "us" {
				t.Fatalf("rgn = %v, want us", rgn)
			}
			if claims, err := k.read(us, tok); err != nil || RegionOf(claims) != "us" {
				t.Errorf("refused in its own region: %v", err)
			}
			for _, secret := range []string{"one", "another"} {
				_, err := k.read(regionTokens(euRegion, secret), tok)
				wantRefused(t, err, "(us): use "+k.url)
			}
			_, err = k.read(none, tok)
			wantRefused(t, err, "(us), which this server has no address for")
		})
	}
}

func TestATokenWithNoRegionIsTheHomeRegions(t *testing.T) {
	none := regionTokens(Region{}, "one")
	for name, k := range tokenKinds {
		t.Run(name, func(t *testing.T) {
			tok, err := k.mint(none)
			if _, ok := payload(t, tok, err)["rgn"]; ok {
				t.Fatal("a token of a deployment with no regions names one")
			}
			for where, s := range map[string]*tokenService{"no regions": none, "the home region": regionTokens(usRegion, "one")} {
				if _, err := k.read(s, tok); err != nil {
					t.Errorf("refused with %s: %v", where, err)
				}
			}
			_, err = k.read(regionTokens(euRegion, "one"), tok)
			wantRefused(t, err, "(the home one, as it names none): use "+strings.Replace(k.url, "us.", "", 1))
		})
	}
}

// What an unverified token says may only word a refusal that names a region
// of the list.
func TestAnUnverifiedRegionIsOnlyAHint(t *testing.T) {
	eu := regionTokens(euRegion, "one")
	for name, tok := range map[string]string{
		"its own region":   sign(t, []byte("forged"), Claims{WorkspaceClaims: WorkspaceClaims{Region: "eu"}}),
		"no region":        sign(t, []byte("forged"), Claims{}),
		"an unlisted one":  sign(t, []byte("forged"), Claims{WorkspaceClaims: WorkspaceClaims{Region: "evil"}}),
		"not a token":      "a.b.c",
		"nothing readable": "",
	} {
		if claims, err := eu.ValidateToken(tok); err == nil || errors.Is(err, ErrOtherRegion) || claims != nil {
			t.Errorf("%s: = %v, %v; want the plain refusal", name, claims, err)
		}
	}
	if err := euRegion.hint("a.b.c"); err != nil {
		t.Errorf("hint for no token = %v", err)
	}
}

// Its region is a session id's too, which the other claims' checks leave be.
func TestMCPSessionIDNamesItsRegion(t *testing.T) {
	us := regionTokens(usRegion, "one")
	tok, err := us.CreateMCPSessionToken(context.Background(), "u", wsA, MCPSession{})
	if rgn := payload(t, tok, err)["rgn"]; rgn != "us" {
		t.Errorf("rgn = %v, want us", rgn)
	}
	if _, err := us.ValidateMCPSessionToken(context.Background(), tok, "u", wsA); err != nil {
		t.Error(err)
	}
}

// A lapsed token of this region is no other region's.
func TestAnInvalidTokenOfThisRegionIsJustInvalid(t *testing.T) {
	us := regionTokens(usRegion, "one")
	tok := sign(t, us.mcpSecret, Claims{RegisteredClaims: jwt.RegisteredClaims{ExpiresAt: jwt.NewNumericDate(time.Now().Add(-time.Hour))}, WorkspaceClaims: WorkspaceClaims{Region: "us"}})
	if _, err := us.ValidateToken(tok); !errors.Is(err, jwt.ErrTokenExpired) {
		t.Errorf("err = %v, want expired", err)
	}
}
