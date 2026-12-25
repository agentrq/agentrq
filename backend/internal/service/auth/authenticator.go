// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import (
	"context"

	"github.com/golang-jwt/jwt/v5"
)

// RootEmail is the address of root's account, which signs in with the root
// access token.
const RootEmail = "root@agentrq.local"

const errAnotherAccount err = "the add-on answered another account than the session's"

// Identity is who a session stands for.
type Identity struct {
	// UserID is the account's base62 id.
	UserID string
	// OrganizationID is the organization the person works in, as an add-on
	// answers it; 0 without one.
	OrganizationID int64
	Email          string
	Name           string
	Picture        string
}

// IsRoot is whether the session is root's.
func (i Identity) IsRoot() bool { return i.Email == RootEmail }

// Claims are the claims of a signed-in person, as a request's context carries
// them.
func (i Identity) Claims() *Claims {
	return &Claims{
		RegisteredClaims: jwt.RegisteredClaims{Subject: i.UserID, Audience: jwt.ClaimStrings{ActorHumanAudience}},
		Email:            i.Email,
		Name:             i.Name,
		Picture:          i.Picture,
	}
}

// Authenticator says who the session token of the `at` cookie stands for.
// Every reader of that cookie asks one.
type Authenticator interface {
	Authenticate(ctx context.Context, token string) (Identity, error)
	// Recheck asks about someone let in before, whose token may have expired
	// since: before their session is renewed, and while a connection of
	// theirs stays open. nil without an add-on that signs people in.
	Recheck(ctx context.Context, who Identity) error
}

type sessionAuthenticator struct{ tokens TokenService }

// NewAuthenticator is the server's own Authenticator: it accepts a token
// CreateToken minted for a session, and nothing else.
func NewAuthenticator(tokens TokenService) Authenticator { return sessionAuthenticator{tokens} }

// AuthenticatorOr is a, or the server's own over tokens when a is nil.
func AuthenticatorOr(a Authenticator, tokens TokenService) Authenticator {
	if a == nil {
		return NewAuthenticator(tokens)
	}
	return a
}

func (a sessionAuthenticator) Authenticate(_ context.Context, token string) (Identity, error) {
	claims, err := a.tokens.ValidateSessionToken(token)
	if err != nil {
		return Identity{}, err
	}
	return Identity{UserID: claims.Subject, Email: claims.Email, Name: claims.Name, Picture: claims.Picture}, nil
}

func (a sessionAuthenticator) Recheck(context.Context, Identity) error { return nil }

type addOnAuthenticator struct {
	own    Authenticator
	tokens TokenService
	ask    func(ctx context.Context, token string) (Identity, error)
}

// NewAddOnAuthenticator asks an add-on about each session the server's own
// check accepts: it may refuse one or name its organization, but never let in
// a token the server refuses, turn it into another account, or keep root out.
func NewAddOnAuthenticator(tokens TokenService, ask func(ctx context.Context, token string) (Identity, error)) Authenticator {
	return addOnAuthenticator{own: NewAuthenticator(tokens), tokens: tokens, ask: ask}
}

func (a addOnAuthenticator) Authenticate(ctx context.Context, token string) (Identity, error) {
	own, err := a.own.Authenticate(ctx, token)
	if err != nil || own.IsRoot() {
		return own, err
	}
	return a.askAbout(ctx, own, token)
}

func (a addOnAuthenticator) askAbout(ctx context.Context, who Identity, token string) (Identity, error) {
	theirs, err := a.ask(ctx, token)
	if err != nil {
		return Identity{}, err
	}
	if theirs.UserID != who.UserID {
		return Identity{}, errAnotherAccount
	}
	return theirs, nil
}

// Recheck asks with a token of its own: the add-on knows a person by one, and
// theirs may have expired.
func (a addOnAuthenticator) Recheck(ctx context.Context, who Identity) error {
	if who.IsRoot() {
		return nil
	}
	token, err := a.tokens.CreateToken(who.UserID, who.Email, who.Name, who.Picture)
	if err != nil {
		return err
	}
	_, err = a.askAbout(ctx, who, token)
	return err
}
