// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import (
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func TestConnectStateSaysWhoStartedAndWhere(t *testing.T) {
	s := NewTokenService(TokenConfig{APISecret: "a", MCPSecret: "m"})
	one, err := s.CreateConnectStateToken("u7", "W42", "slack")
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.ValidateConnectStateToken(one, "slack")
	if err != nil || got.UserID != "u7" || got.WorkspaceID != "W42" || got.ID == "" {
		t.Errorf("state = %+v, %v", got, err)
	}
	two, _ := s.CreateConnectStateToken("u7", "W42", "slack")
	if again, _ := s.ValidateConnectStateToken(two, "slack"); again.ID == got.ID {
		t.Error("two states share an ID, so the second could not be spent")
	}
}

func TestConnectStateIsShortLived(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := NewTokenService(TokenConfig{APISecret: "a", MCPSecret: "m"})
		state, _ := s.CreateConnectStateToken("u7", "W42", "slack")
		time.Sleep(ConnectStateTTL - time.Second)
		if _, err := s.ValidateConnectStateToken(state, "slack"); err != nil {
			t.Errorf("within its time: %v", err)
		}
		time.Sleep(2 * time.Second)
		got, err := s.ValidateConnectStateToken(state, "slack")
		if !errors.Is(err, ErrConnectStateExpired) || got.WorkspaceID != "W42" {
			t.Errorf("too late: %+v, %v; want the workspace to go back to", got, err)
		}
		if got, err := s.ValidateConnectStateToken(state, "other"); err == nil || errors.Is(err, ErrConnectStateExpired) || got != (ConnectState{}) {
			t.Errorf("too late, of another service: %+v, %v", got, err)
		}
	})
}

func TestConnectStateRefusesOtherTokens(t *testing.T) {
	s := NewTokenService(TokenConfig{APISecret: "a", MCPSecret: "m", Region: usRegion}).(*tokenService)
	state := func(from TokenService) string {
		tok, err := from.CreateConnectStateToken("u7", "W42", "slack")
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	signIn, _ := s.CreateOAuthStateToken("W42", "slack")
	unsigned, _ := jwt.NewWithClaims(jwt.SigningMethodNone, connectStateClaims{WorkspaceID: "W42"}).SignedString(jwt.UnsafeAllowNoneSignatureType)
	for name, tok := range map[string]string{
		"a sign-in's state": signIn,
		"another key's":     state(NewTokenService(TokenConfig{APISecret: "b", MCPSecret: "m", Region: usRegion})),
		"another region's":  state(NewTokenService(TokenConfig{APISecret: "a", MCPSecret: "m", Region: euRegion})),
		"one with no key":   unsigned,
		"nothing":           "",
	} {
		if got, err := s.ValidateConnectStateToken(tok, "slack"); err == nil || got != (ConnectState{}) {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
	}
	if _, err := s.ValidateConnectStateToken(state(s), "slack"); err != nil {
		t.Errorf("its own: %v", err)
	}
	if _, err := s.ValidateOAuthStateToken(state(s), "slack"); err == nil {
		t.Error("a sign-in accepted a connect's state")
	}
}
