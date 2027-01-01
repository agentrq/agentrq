// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
)

// A token on another account is of its own kind: a server that looks for the
// plain kind, as one that does not know `acc` does, refuses it.
func TestAnotherAccountsTokensHaveTheirOwnAudience(t *testing.T) {
	tokens := NewTokenService(TokenConfig{APISecret: "api", MCPSecret: "mcp"})
	own, err := tokens.CreateToken("p", "p", "a@b.com", "A", "")
	if err != nil {
		t.Fatal(err)
	}
	other, _ := tokens.CreateToken("p", "a", "a@b.com", "A", "")
	terminal, _ := tokens.CreateTerminalTicket("p", "a", "7")
	browser, _ := tokens.CreateBrowserTicket("p", "a")
	for token, plain := range map[string]string{own: "", other: ActorHumanAudience, terminal: TerminalTicketAudience, browser: BrowserTicketAudience} {
		claims := &Claims{}
		if _, err := jwt.ParseWithClaims(token, claims, func(*jwt.Token) (any, error) { return []byte("api"), nil }); err != nil {
			t.Fatal(err)
		}
		if plain == "" {
			if claims.Account != "" || !slices.Equal(claims.Audience, []string{ActorHumanAudience}) {
				t.Errorf("the own account's token changed: %+v", claims)
			}
			continue
		}
		if claims.Account != "a" || HasAudience(claims, plain) || !HasAudience(claims, plain+":account") {
			t.Errorf("%s: %+v", plain, claims)
		}
	}
	for name, ok := range map[string]func() (*Claims, error){
		"session":  func() (*Claims, error) { return tokens.ValidateSessionToken(other) },
		"terminal": func() (*Claims, error) { return tokens.ValidateTerminalTicket(terminal, "7") },
		"browser":  func() (*Claims, error) { return tokens.ValidateBrowserTicket(browser) },
	} {
		if claims, err := ok(); err != nil || claims.AccountID() != "a" {
			t.Errorf("%s: %+v, %v", name, claims, err)
		}
	}
	// Neither kind passes for the other.
	for name, claims := range map[string]Claims{
		"an account under the plain kind": {Account: "a", RegisteredClaims: jwt.RegisteredClaims{Subject: "p", Audience: jwt.ClaimStrings{ActorHumanAudience}}},
		"no account under the other kind": {RegisteredClaims: jwt.RegisteredClaims{Subject: "p", Audience: jwt.ClaimStrings{ActorHumanAudience + ":account"}}},
	} {
		token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte("api"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tokens.ValidateSessionToken(token); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestASessionOnAnotherAccount(t *testing.T) {
	ctx := t.Context()
	tokens := NewTokenService(TokenConfig{APISecret: "api", MCPSecret: "mcp"})
	session, _ := tokens.CreateToken("p", "a", "a@b.com", "A", "")
	root, _ := tokens.CreateToken("r", "a", rootaccount.Email, "Root", "")
	signedIn := func(context.Context, string) (Identity, error) {
		return Identity{PersonID: "p", OrganizationID: 7}, nil
	}
	answering := func(may bool, err error) WorksOn {
		return func(_ context.Context, person, account string) (bool, error) {
			if person != "p" || account != "a" {
				t.Errorf("asked about %s on %s", person, account)
			}
			return may, err
		}
	}
	// The server's own says which account, and asks nobody.
	if who, err := NewAuthenticator(tokens).Authenticate(ctx, session); err != nil || who.AccountID() != "a" || who.PersonID != "p" {
		t.Errorf("read %+v, %v", who, err)
	}
	for name, tc := range map[string]struct {
		authn   Authenticator
		token   string
		refused error
	}{
		"they may":               {NewAddOnAuthenticator(tokens, 0, signedIn, answering(true, nil)), session, nil},
		"they may not":           {NewAddOnAuthenticator(tokens, 0, signedIn, answering(false, nil)), session, ErrAccountNotAllowed},
		"no answer":              {NewAddOnAuthenticator(tokens, 0, signedIn, answering(true, errors.New("down"))), session, ErrUnavailable},
		"an add-on with none":    {NewAddOnAuthenticator(tokens, 0, signedIn, nil), session, ErrAccountNotAllowed},
		"root never switches":    {NewAddOnAuthenticator(tokens, 0, signedIn, answering(true, nil)), root, ErrAccountNotAllowed},
		"no add-on, root":        {NewRootAuthenticator(tokens), root, ErrAccountNotAllowed},
		"no add-on, anyone else": {NewRootAuthenticator(tokens), session, errNotSignedInForTest},
	} {
		who, err := tc.authn.Authenticate(ctx, tc.token)
		switch {
		case errors.Is(tc.refused, errNotSignedInForTest):
			if err == nil {
				t.Errorf("%s: let in %+v", name, who)
			}
		case !errors.Is(err, tc.refused):
			t.Errorf("%s: %v, want %v", name, err, tc.refused)
		case tc.refused == nil && (who.AccountID() != "a" || who.OrganizationID != 7):
			t.Errorf("%s: %+v", name, who)
		case tc.refused != nil && who != (Identity{}):
			t.Errorf("%s: refused with %+v", name, who)
		}
	}
}

// An open connection closes once its person may no longer work on the account,
// and stays while the add-on does not say.
func TestWatchClosesWhenTheAccountIsTaken(t *testing.T) {
	tokens := NewTokenService(TokenConfig{APISecret: "api", MCPSecret: "mcp"})
	var answer atomic.Int32 // 0 yes, 1 no answer, 2 no
	a := NewAddOnAuthenticator(tokens, time.Millisecond, func(context.Context, string) (Identity, error) {
		return Identity{PersonID: "p"}, nil
	}, func(context.Context, string, string) (bool, error) {
		switch answer.Load() {
		case 1:
			return false, errors.New("down")
		case 2:
			return false, nil
		}
		return true, nil
	})
	who := Identity{PersonID: "p", Account: "a"}
	out := a.Watch(t.Context(), func(context.Context) (Identity, error) { return who, nil })
	for _, then := range []int32{1, 2} {
		select {
		case <-out:
			t.Fatal("closed early")
		case <-time.After(30 * time.Millisecond):
		}
		answer.Store(then)
	}
	select {
	case <-out:
	case <-time.After(5 * time.Second):
		t.Error("still open")
	}
}

// Root's open connection to its own account stays without an add-on; a
// session naming another account does not.
func TestRootsWatchOfAnotherAccountCloses(t *testing.T) {
	a := NewRootAuthenticator(NewTokenService(TokenConfig{APISecret: "api", MCPSecret: "mcp"}))
	select {
	case <-a.Watch(context.Background(), func(context.Context) (Identity, error) {
		return Identity{PersonID: "r", Account: "a", Email: rootaccount.Email}, nil
	}):
	default:
		t.Error("stays open")
	}
}

func TestShowsAccount(t *testing.T) {
	own, other := Identity{PersonID: "p"}, Identity{PersonID: "p", Account: "a"}
	for name, tc := range map[string]struct {
		who   Identity
		named string
		want  bool
	}{
		"own, unnamed": {own, "", true}, "own, named": {own, "p", true}, "own, another": {own, "a", false},
		"other, unnamed": {other, "", false}, "other, named": {other, "a", true}, "other, the person": {other, "p", false},
	} {
		if got := tc.who.ShowsAccount(tc.named); got != tc.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

const errNotSignedInForTest err = "any refusal"
