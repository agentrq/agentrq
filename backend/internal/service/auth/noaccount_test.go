// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
)

func TestASessionWithNoAccountOfItsOwn(t *testing.T) {
	tokens := NewTokenService(TokenConfig{APISecret: "api", MCPSecret: "mcp"})
	own, _ := tokens.CreateToken("p", "p", "a@b.com", "A", "")
	other, _ := tokens.CreateToken("p", "a", "a@b.com", "A", "")
	root, _ := tokens.CreateToken("r", "r", rootaccount.Email, "Root", "")
	for name, tc := range map[string]struct {
		token   string
		none    bool
		failing error
		want    error
		asked   int
	}{
		"has one":                 {token: own, asked: 1},
		"has none":                {token: own, none: true, want: ErrNoAccount, asked: 1},
		"no answer":               {token: own, failing: errors.New("down"), want: ErrUnavailable, asked: 1},
		"a yes that failed":       {token: own, none: true, failing: errors.New("down"), want: ErrUnavailable, asked: 1},
		"on another account":      {token: other, none: true},
		"root is not asked about": {token: root, none: true},
	} {
		asked := 0
		a := NewAddOnAuthenticator(tokens, 0, func(context.Context, string) (Identity, error) {
			return Identity{PersonID: "p"}, nil
		}, func(context.Context, string, string) (bool, error) { return true, nil }, func(_ context.Context, person string) (bool, error) {
			if asked++; person != "p" {
				t.Errorf("%s: asked about %s", name, person)
			}
			return tc.none, tc.failing
		})
		who, err := a.Authenticate(t.Context(), tc.token)
		if !errors.Is(err, tc.want) || asked != tc.asked {
			t.Errorf("%s: %v, asked %d times; want %v, %d", name, err, asked, tc.want, tc.asked)
		}
		// Only the state itself comes with who they are.
		if known := who.PersonID != ""; known != (tc.want == nil || errors.Is(tc.want, ErrNoAccount)) {
			t.Errorf("%s: answers %+v", name, who)
		}
	}
}

func TestWatchClosesOnceTheirAccountIsNone(t *testing.T) {
	a := NewAddOnAuthenticator(NewTokenService(TokenConfig{APISecret: "api", MCPSecret: "mcp"}), time.Millisecond, func(context.Context, string) (Identity, error) {
		return Identity{PersonID: "p"}, nil
	}, nil, func(context.Context, string) (bool, error) { return true, nil })
	select {
	case <-a.Watch(t.Context(), func(context.Context) (Identity, error) { return Identity{PersonID: "p"}, nil }):
	case <-time.After(5 * time.Second):
		t.Fatal("the connection stays open")
	}
}

func TestADeviceTokenIsWrittenAgainNowAndThen(t *testing.T) {
	s := NewTokenService(TokenConfig{APISecret: "api", MCPSecret: "mcp"})
	made := func(ago time.Duration, audience string) string {
		token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, Claims{RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(DeviceTokenTTL - ago)), Audience: jwt.ClaimStrings{audience},
		}}).SignedString([]byte("api"))
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	day := 24 * time.Hour
	for name, tc := range map[string]struct {
		token string
		aged  bool
	}{
		"new":         {made(0, DeviceAudience), false},
		"29 days old": {made(29*day, DeviceAudience), false},
		"31 days old": {made(31*day, DeviceAudience), true},
		"ended":       {made(DeviceTokenTTL+day, DeviceAudience), false},
		"no device's": {made(31*day, ActorHumanAudience), false},
		"none":        {"", false},
	} {
		if got := s.DeviceTokenAged(tc.token); got != tc.aged {
			t.Errorf("%s: %v, want %v", name, got, tc.aged)
		}
	}
}
