// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"fmt"

	"github.com/gofiber/fiber/v3"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/closedaccounts"
	handlerapi "github.com/agentrq/agentrq/backend/internal/handler/api"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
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
	// Without it, agents would keep every right beside the people let in.
	case authn != nil && authn.WorksOn != nil && authn.Shared == nil:
		return fmt.Errorf("add-on %s: Authn.WorksOn needs Authn.Shared", a.Name)
	case authn == nil || authn.NoAccount == nil:
		return nil
	case authn.NoAccount.Is == nil || len(authn.NoAccount.Pages) == 0:
		return fmt.Errorf("add-on %s: NoAccount needs Is and Pages", a.Name)
	}
	if err := closedaccounts.CheckPages("NoAccount", authn.NoAccount.Pages); err != nil {
		return fmt.Errorf("add-on %s: %w", a.Name, err)
	}
	return nil
}

// addOnAuthn is the add-on that signs people in; nil when none is on, and only
// root signs in. One that is on but could not be built answers for nobody
// rather than refuse them, so their sessions are there once it runs again. off
// says so, for the login page to. moved says the accounts are no longer the
// server's.
func addOnAuthn(c config.Service, built []builtAddOn, moved bool) (authn *addon.Authn, off bool) {
	for _, b := range built {
		if b.parts.Authn != nil {
			return b.parts.Authn, false
		}
	}
	for _, a := range addon.Registered() {
		if on, _ := addon.Enabled(c, a); on && a.SignsIn {
			back := "Run it, with a license that covers it"
			if moved {
				back = "An add-on took the accounts, so turning it off brings nobody back. " + rootOnlyWayBack
			}
			zlog.Warn().Str("addon", a.Name).Msg("[app] only root can sign in: the add-on that signs people in is on but not running. " + back)
			return &addon.Authn{
				Routes:       func(fiber.Router) {},
				Authenticate: func(context.Context, string) (addon.Identity, error) { return addon.Identity{}, auth.ErrUnavailable },
				LoginPage:    func(context.Context) addon.LoginPage { return addon.LoginPage{} },
				// Nor is it known who else works on an account, and an agent's
				// token outlives the start that ran the add-on.
				Shared: func(context.Context, int64) (bool, error) { return false, auth.ErrUnavailable },
			}, true
		}
	}
	return nil, false
}

// sharedAccounts is what a says of who else can work on an account; nil, nobody.
func sharedAccounts(a *addon.Authn) func(ctx context.Context, accountID int64) (bool, error) {
	if a == nil {
		return nil
	}
	return a.Shared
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
			return mapper.FromIdentityToAddOnIdentity(id), nil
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
func signedInIdentity(c fiber.Ctx) addon.Identity {
	return mapper.FromIdentityToAddOnIdentity(handlerapi.SignedIn(c))
}
