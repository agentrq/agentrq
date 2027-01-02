// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
	svclog "github.com/agentrq/agentrq/backend/internal/service/log"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
)

const errAnotherAccount err = "the add-on answered another account than the session's"

// ErrAccountNotAllowed is a session on an account its person may not work
// on: they are signed in, and their own account is theirs still.
const ErrAccountNotAllowed err = "account_not_allowed"

// ErrNoAccount is a session on its person's own account when they have none to
// work in. It comes with who they are: a door that opens to them what is the
// person's alone reads it, and every other refuses it as any error.
const ErrNoAccount err = "no_account"

// AccountRefused is the reason of an err about the account a session is on, to
// answer with a 403; "" for any other. The person is signed in all the same.
func AccountRefused(err error) string {
	for _, about := range []error{ErrAccountNotAllowed, ErrNoAccount} {
		if errors.Is(err, about) {
			return about.Error()
		}
	}
	return ""
}

// Identity is who a session stands for.
type Identity struct {
	// PersonID is who is signed in, base62.
	PersonID string
	// Account is the account the person works on, when it is not their own.
	// AccountID reads it.
	Account string
	// OrganizationID is the organization the person works in, as an add-on
	// answers it; 0 without one.
	OrganizationID int64
	// OrganizationName labels the selected account on the OAuth consent page.
	OrganizationName string
	// ForItsAccount is set to ask about an account and not about a person at
	// work in it, who may have none of their own while others work there.
	ForItsAccount bool
	Email         string
	Name          string
	Picture       string
	// App is the app that asks for the person; nil for the person.
	App *addon.App
}

// AccountID is the account whose things the person works on.
func (i Identity) AccountID() string { return cmp.Or(i.Account, i.PersonID) }

// ShowsAccount is whether a page that names the account it was loaded for,
// named, shows the session's. A page that names none shows the person's own.
func (i Identity) ShowsAccount(named string) bool {
	if named == "" {
		return i.Account == ""
	}
	return named == i.AccountID()
}

// IsRoot is whether the session is root's.
func (i Identity) IsRoot() bool { return i.Email == rootaccount.Email }

// Claims are the claims of a signed-in person, as a request's context carries
// them.
func (i Identity) Claims() *Claims {
	return &Claims{
		RegisteredClaims: jwt.RegisteredClaims{Subject: i.PersonID, Audience: jwt.ClaimStrings{ActorHumanAudience}},
		Email:            i.Email,
		Name:             i.Name,
		Picture:          i.Picture,
	}
}

// ErrUnavailable is a session the add-on that signs people in could not answer
// about: the person is not signed out, and may try again. One it keeps out is
// addon.ErrNotSignedIn.
const ErrUnavailable err = "cannot tell who is signed in right now, try again"

const (
	// AskWait bounds each question to the add-on.
	AskWait = 10 * time.Second
	// askGrace is the add-on's to answer in once its ctx has ended.
	askGrace = 500 * time.Millisecond
	// recheckEvery is how often Watch asks, unless told.
	recheckEvery = 30 * time.Second
)

// Authenticator says who the session token of the `at` cookie stands for.
// Every reader of that cookie asks one.
type Authenticator interface {
	Authenticate(ctx context.Context, token string) (Identity, error)
	// Recheck asks about someone let in before, whose token may have expired
	// since, as before their session is renewed. nil while they may stay.
	Recheck(ctx context.Context, who Identity) error
	// Identify is Recheck with the answer: who with the organization the
	// add-on puts them in.
	Identify(ctx context.Context, who Identity) (Identity, error)
	// Watch rechecks the person of an open connection every so often until ctx
	// ends, and closes the channel once they are kept out. A nil channel keeps
	// nobody out. Asking an add-on, who answering addon.ErrNotSignedIn or an
	// error AccountRefused has a reason for keeps them out too, and another
	// error of who does not.
	Watch(ctx context.Context, who func(ctx context.Context) (Identity, error)) <-chan struct{}
}

// AppToken is the access token of an app in an Authorization header, "" with
// none. Any other is not read: a proxy in front may add one for itself.
func AppToken(header string) string {
	scheme, token, _ := strings.Cut(header, " ")
	if !strings.EqualFold(scheme, "Bearer") || addon.AppTokenAccount(token) == 0 {
		return ""
	}
	return token
}

// SessionCookie is the token to read of values, the `at` cookies a request
// carries: see OwnCookie. It says nothing of who that is, or whether it holds:
// ask an Authenticator.
func SessionCookie(tokens TokenService, values []string) string {
	// Not a method value, which would panic on no tokens before any check.
	return OwnCookie(values, func(token string) (*Claims, error) { return tokens.ValidateSessionToken(token) })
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
	return Identity{PersonID: claims.Subject, Account: claims.Account, Email: claims.Email, Name: claims.Name, Picture: claims.Picture}, nil
}

func (a sessionAuthenticator) Recheck(context.Context, Identity) error { return nil }

func (a sessionAuthenticator) Identify(_ context.Context, who Identity) (Identity, error) {
	return who, nil
}

func (a sessionAuthenticator) Watch(context.Context, func(context.Context) (Identity, error)) <-chan struct{} {
	return nil
}

type rootAuthenticator struct{ own sessionAuthenticator }

// NewRootAuthenticator is the Authenticator of a server no add-on signs people
// in on: of the sessions NewAuthenticator accepts, it takes root's alone, and
// keeps everyone else out as signed out, also one signed in before.
func NewRootAuthenticator(tokens TokenService) Authenticator {
	return rootAuthenticator{own: sessionAuthenticator{tokens}}
}

func (a rootAuthenticator) Authenticate(ctx context.Context, token string) (Identity, error) {
	who, err := a.own.Authenticate(ctx, token)
	if err != nil {
		return Identity{}, err
	}
	return a.Identify(ctx, who)
}

func (a rootAuthenticator) Recheck(ctx context.Context, who Identity) error {
	_, err := a.Identify(ctx, who)
	return err
}

func (a rootAuthenticator) Identify(_ context.Context, who Identity) (Identity, error) {
	if !who.IsRoot() {
		return Identity{}, addon.ErrNotSignedIn
	}
	// Root works on its own account alone, as everyone does with no add-on.
	if who.Account != "" {
		return Identity{}, ErrAccountNotAllowed
	}
	return who, nil
}

// Watch asks once: a connection is root's or it is not. A ticket made before
// the add-on went names its person by id, and who they are is read here.
func (a rootAuthenticator) Watch(ctx context.Context, who func(ctx context.Context) (Identity, error)) <-chan struct{} {
	if id, err := who(ctx); err == nil && id.IsRoot() && id.Account == "" {
		return nil
	}
	out := make(chan struct{})
	close(out)
	return out
}

type addOnAuthenticator struct {
	own    Authenticator
	tokens TokenService
	every  time.Duration
	ask    func(ctx context.Context, token string) (Identity, error)
	// worksOn is nil for an add-on that lets nobody work on another account.
	worksOn WorksOn
	// noAccount is nil where everyone has an account of their own.
	noAccount NoAccount
}

// WorksOn says whether personID may work on accountID, which is not their own.
type WorksOn func(ctx context.Context, personID, accountID string) (bool, error)

// NoAccount says whether personID has no account of their own to work in.
type NoAccount func(ctx context.Context, personID string) (bool, error)

// NewAddOnAuthenticator asks an add-on about each session the server's own
// check accepts: it may refuse one or name its organization, but never let in
// a token the server refuses, turn it into another account, or keep root out.
// every is how often Watch asks, 0 for 30 s. A session on another account than
// the person's is asked of worksOn too, each time, and one on their own of
// noAccount, when given.
func NewAddOnAuthenticator(tokens TokenService, every time.Duration, ask func(ctx context.Context, token string) (Identity, error), worksOn WorksOn, noAccount ...NoAccount) Authenticator {
	return addOnAuthenticator{own: NewAuthenticator(tokens), tokens: tokens, every: every, ask: ask, worksOn: worksOn, noAccount: append(noAccount, nil)[0]}
}

func (a addOnAuthenticator) Authenticate(ctx context.Context, token string) (Identity, error) {
	own, err := a.own.Authenticate(ctx, token)
	if err != nil {
		return Identity{}, err
	}
	if own.IsRoot() {
		return a.onAccount(ctx, own)
	}
	return a.askAbout(ctx, own, token)
}

func (a addOnAuthenticator) askAbout(ctx context.Context, who Identity, token string) (Identity, error) {
	// A copy: Fiber reuses a cookie's memory after the request, and an add-on
	// that kept the token, in a cache say, would find another's in its place.
	token = strings.Clone(token)
	theirs, err := AskAddOn(ctx, AskWait, func(ctx context.Context) (Identity, error) { return a.ask(ctx, token) })
	switch {
	case errors.Is(err, addon.ErrNotSignedIn):
		return Identity{}, err
	case err != nil:
		return Identity{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	case theirs.PersonID != who.PersonID:
		return Identity{}, fmt.Errorf("%w: %w", ErrUnavailable, errAnotherAccount)
	}
	// The rest is the server's own: an add-on that answers an id and an
	// organization alone would blank the name, and one that answered root's
	// address would never be asked again.
	who.OrganizationID = theirs.OrganizationID
	who.OrganizationName = theirs.OrganizationName
	return a.onAccount(ctx, who)
}

// onAccount is who, when they may work on the account their session is on.
// An add-on that does not answer is no yes, and no turn to their own account.
func (a addOnAuthenticator) onAccount(ctx context.Context, who Identity) (Identity, error) {
	if who.Account == "" {
		if who.IsRoot() || who.ForItsAccount || a.noAccount == nil {
			return who, nil
		}
		none, err := AskAddOn(ctx, AskWait, func(ctx context.Context) (bool, error) { return a.noAccount(ctx, who.PersonID) })
		if err != nil {
			return Identity{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
		}
		if none {
			return who, ErrNoAccount
		}
		return who, nil
	}
	if who.IsRoot() || a.worksOn == nil {
		return Identity{}, ErrAccountNotAllowed
	}
	may, err := AskAddOn(ctx, AskWait, func(ctx context.Context) (bool, error) { return a.worksOn(ctx, who.PersonID, who.Account) })
	if err != nil {
		return Identity{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	if !may {
		return Identity{}, ErrAccountNotAllowed
	}
	return who, nil
}

// AskAddOn is what an add-on answers within wait, or by
// ctx's deadline if that comes first, and
// ErrUnavailable when it panics or has not by then, even if it ignores ctx. Its
// ctx ends askGrace before the wait does, to answer with what it has.
func AskAddOn[T any](ctx context.Context, wait time.Duration, ask func(ctx context.Context) (T, error)) (T, error) {
	type answer struct {
		v   T
		err error
	}
	if by, ok := ctx.Deadline(); ok {
		wait = min(wait, time.Until(by))
	}
	ctx, cancel := context.WithTimeout(ctx, wait-min(askGrace, wait/2))
	defer cancel()
	late := time.NewTimer(wait)
	defer late.Stop()
	got := make(chan answer, 1)
	go func() {
		var a answer
		defer func() {
			if r := recover(); r != nil {
				zlog.Error().Str("panic", svclog.Panic(r)).Bytes("stack", debug.Stack()).Msg("an add-on panicked while the server asked it")
				a = answer{err: ErrUnavailable}
			}
			got <- a
		}()
		a.v, a.err = ask(ctx)
	}()
	select {
	case a := <-got:
		return a.v, a.err
	case <-late.C:
		var none T
		return none, fmt.Errorf("%w: no answer in %s", ErrUnavailable, wait)
	}
}

// Recheck asks with a token of its own: the add-on knows a person by one, and
// theirs may have expired.
func (a addOnAuthenticator) Recheck(ctx context.Context, who Identity) error {
	_, err := a.aboutPerson(ctx, who)
	return err
}

func (a addOnAuthenticator) Identify(ctx context.Context, who Identity) (Identity, error) {
	now, err := a.aboutPerson(ctx, who)
	if err != nil || now.Account == "" {
		return now, err
	}
	// The organization is the account's, so asked again with a token on it: only
	// now, as the server refuses one on an account that is gone.
	token, err := a.tokens.CreateToken(now.PersonID, now.Account, now.Email, now.Name, now.Picture)
	if err != nil {
		return Identity{}, err
	}
	return a.askAbout(ctx, now, token)
}

// aboutPerson asks whether who may stay, on the account they are on.
func (a addOnAuthenticator) aboutPerson(ctx context.Context, who Identity) (Identity, error) {
	if who.IsRoot() {
		return a.onAccount(ctx, who)
	}
	// The add-on is asked about the person: the account is asked of worksOn.
	token, err := a.tokens.CreateToken(who.PersonID, who.PersonID, who.Email, who.Name, who.Picture)
	if err != nil {
		return Identity{}, err
	}
	return a.askAbout(ctx, who, token)
}

// Watch asks apart from the connection's own work, which a slow add-on would
// stall.
func (a addOnAuthenticator) Watch(ctx context.Context, who func(ctx context.Context) (Identity, error)) <-chan struct{} {
	out := make(chan struct{})
	go func() {
		// Closed: a connection nothing asks about any more is not left open.
		defer recovery.Log("asking an add-on about an open connection", func() { close(out) })
		t := time.NewTicker(cmp.Or(a.every, recheckEvery))
		defer t.Stop()
		// At once too: a ticket the connection opened with may be older than
		// the add-on's change of mind.
		for {
			id, err := who(ctx)
			if err == nil {
				err = a.Recheck(ctx, id)
			}
			if errors.Is(err, addon.ErrNotSignedIn) || AccountRefused(err) != "" {
				close(out)
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
	return out
}
