// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"fmt"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	handlerapi "github.com/agentrq/agentrq/backend/internal/handler/api"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

// checkAddOnAuthn refuses an add-on that signs people in when it lacks a part
// of it, or when an add-on built before it does so already.
func checkAddOnAuthn(name string, a *addon.Authn, before []builtAddOn) error {
	if a == nil {
		return nil
	}
	if a.Routes == nil || a.Authenticate == nil || a.LoginPage == nil {
		return fmt.Errorf("add-on %s: Authn needs Routes, Authenticate and LoginPage", name)
	}
	for _, b := range before {
		if b.parts.Authn != nil {
			return fmt.Errorf("add-on %s: %s already signs people in", name, b.name)
		}
	}
	return nil
}

// addOnAuthn is the add-on that signs people in; nil when the server does.
func addOnAuthn(built []builtAddOn) *addon.Authn {
	for _, b := range built {
		if b.parts.Authn != nil {
			return b.parts.Authn
		}
	}
	return nil
}

// newAuthenticator says who a session stands for: own, and then the add-on
// that signs people in, when there is one.
func newAuthenticator(own auth.Authenticator, a *addon.Authn) auth.Authenticator {
	if a == nil {
		return own
	}
	return auth.NewAddOnAuthenticator(own, func(ctx context.Context, token string) (auth.Identity, error) {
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
