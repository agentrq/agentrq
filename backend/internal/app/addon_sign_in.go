// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	handlerapi "github.com/agentrq/agentrq/backend/internal/handler/api"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/config"
)

// checkOneSignsIn refuses a config with two add-ons on that sign people in.
func checkOneSignsIn(c config.Service) error {
	first := ""
	for _, a := range addon.Registered() {
		if on, _ := addon.Enabled(c, a); !on || !a.SignsIn {
			continue
		}
		if first != "" {
			return fmt.Errorf("add-on %s: %s already signs people in, turn one off", a.Name, first)
		}
		first = a.Name
	}
	return nil
}

// checkAddOnAuthn refuses an add-on that signs people in when it lacks a part
// of it, or does not say so where checkOneSignsIn reads it.
func checkAddOnAuthn(a addon.AddOn, authn *addon.Authn) error {
	switch {
	case (authn != nil) != a.SignsIn:
		return fmt.Errorf("add-on %s: SignsIn and Parts.Authn go together", a.Name)
	case authn != nil && (authn.Routes == nil || authn.Authenticate == nil || authn.LoginPage == nil):
		return fmt.Errorf("add-on %s: Authn needs Routes, Authenticate and LoginPage", a.Name)
	}
	return nil
}

// addOnAuthn is the add-on that signs people in; nil when the server does. One
// that is on but could not be built still takes the server's place, with root
// alone let in: falling back would let in the people it keeps out. It answers
// for nobody rather than refuse them, so their sessions are there once it runs
// again. off says so, for the login page to. moved says the accounts are no
// longer the server's, so that turning the add-on off brings nobody back.
func addOnAuthn(c config.Service, built []builtAddOn, moved bool) (authn *addon.Authn, off bool) {
	for _, b := range built {
		if b.parts.Authn != nil {
			return b.parts.Authn, false
		}
	}
	for _, a := range addon.Registered() {
		if on, _ := addon.Enabled(c, a); on && a.SignsIn {
			back := "Turn it off for the server's own sign-in"
			if moved {
				back = "An add-on took the accounts, so turning it off brings nobody back. " + rootOnlyWayBack
			}
			zlog.Warn().Str("addon", a.Name).Msg("[app] only root can sign in: the add-on that signs people in is on but not running. " + back)
			return &addon.Authn{
				Routes:       func(fiber.Router) {},
				Authenticate: func(context.Context, string) (addon.Identity, error) { return addon.Identity{}, auth.ErrUnavailable },
				LoginPage:    func(context.Context) addon.LoginPage { return addon.LoginPage{} },
			}, true
		}
	}
	return nil, false
}

// newAuthenticator says who a session stands for: the server's own check, and
// then the add-on that signs people in, when there is one, asked again every
// recheckEvery about a connection that stays open.
func newAuthenticator(tokens auth.TokenService, a *addon.Authn, recheckEvery time.Duration) auth.Authenticator {
	if a == nil {
		return auth.NewAuthenticator(tokens)
	}
	return auth.NewAddOnAuthenticator(tokens, recheckEvery, func(ctx context.Context, token string) (auth.Identity, error) {
		id, err := a.Authenticate(ctx, token)
		if err != nil {
			return auth.Identity{}, err
		}
		return auth.Identity{
			UserID: monoflake.ID(id.UserID).String(), OrganizationID: id.OrganizationID,
			Email: id.Email, Name: id.Name, Picture: id.Picture,
		}, nil
	})
}

// keptOut watches over an account's open connection, and closes the channel
// once the add-on that signs people in keeps the account out. The account is
// read each time: a ticket names it by id alone, and root is known by address.
func keptOut(authn auth.Authenticator, accounts userFinder) func(ctx context.Context, userID int64) <-chan struct{} {
	return func(ctx context.Context, userID int64) <-chan struct{} {
		return authn.Watch(ctx, func(ctx context.Context) (auth.Identity, error) { return identityOf(ctx, accounts, userID) })
	}
}

const (
	// sendWait is an add-on's to answer in before something is sent.
	sendWait = 2 * time.Second
	// sendRest is how long one that let it pass is not asked again.
	sendRest = 30 * time.Second
)

// isKeptOut asks once, before an account is sent something; nil without an
// add-on. One that only fails keeps nobody out. One that hangs is left alone
// for a while: every account's email waits on the same two workers.
func isKeptOut(a *addon.Authn, authn auth.Authenticator, accounts userFinder, wait time.Duration) func(ctx context.Context, userID int64) bool {
	if a == nil {
		return nil
	}
	var hung atomic.Int64 // when it last did, in Unix nanoseconds
	return func(ctx context.Context, userID int64) bool {
		if time.Since(time.Unix(0, hung.Load())) < sendRest {
			return false
		}
		who, err := identityOf(ctx, accounts, userID)
		if err != nil {
			return false
		}
		ctx, cancel := context.WithTimeout(ctx, wait)
		defer cancel()
		asked := time.Now()
		err = authn.Recheck(ctx, who)
		if errors.Is(err, auth.ErrUnavailable) && time.Since(asked) >= wait/2 {
			hung.Store(time.Now().UnixNano())
		}
		return errors.Is(err, addon.ErrNotSignedIn)
	}
}

type userFinder interface {
	FindUserByID(ctx context.Context, id int64) (entity.User, error)
}

func identityOf(ctx context.Context, accounts userFinder, userID int64) (auth.Identity, error) {
	u, err := accounts.FindUserByID(ctx, userID)
	return auth.Identity{UserID: monoflake.ID(userID).String(), Email: u.Email, Name: u.Name, Picture: u.Picture}, err
}

func toAddOnIdentity(id auth.Identity) addon.Identity {
	return addon.Identity{
		UserID: monoflake.IDFromBase62(id.UserID).Int64(), OrganizationID: id.OrganizationID,
		Email: id.Email, Name: id.Name, Picture: id.Picture,
	}
}

// signIn is Host.SignIn. All but Authenticate is the REST handler's, which is
// built after the add-ons, so each function reads it when called.
func (s *addOnServices) signIn() addon.SignIn {
	return addon.SignIn{
		Authenticate: func(ctx context.Context, token string) (addon.Identity, error) {
			id, err := s.authn.Authenticate(ctx, token)
			if err != nil {
				return addon.Identity{}, err
			}
			return toAddOnIdentity(id), nil
		},
		Begin: func(c fiber.Ctx, provider string) (string, error) { return s.sessions.SignIn().Begin(c, provider) },
		Finish: func(c fiber.Ctx, provider string) (addon.StartedSignIn, error) {
			return s.sessions.SignIn().Finish(c, provider)
		},
		RedirectURL: func(raw string) string { return s.sessions.SignIn().RedirectURL(raw) },
		CallbackURL: func(c fiber.Ctx, path string) string { return s.sessions.SignIn().CallbackURL(c, path) },
		Account: func(ctx context.Context, p addon.Person) (addon.User, error) {
			return s.sessions.SignIn().Account(ctx, p)
		},
		Start:   func(c fiber.Ctx, n addon.NewSession) error { return s.sessions.SignIn().Start(c, n) },
		Refresh: func(c fiber.Ctx) error { return s.sessions.SignIn().Refresh(c) },
		End:     func(c fiber.Ctx) { s.sessions.SignIn().End(c) },
		Refuse:  func(c fiber.Ctx, r addon.SignInRefusal) error { return s.sessions.SignIn().Refuse(c, r) },
	}
}

// signedInIdentity is Host.Identity.
func signedInIdentity(c fiber.Ctx) addon.Identity { return toAddOnIdentity(handlerapi.SignedIn(c)) }
