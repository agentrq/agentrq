// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"cmp"
	"context"
	"errors"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
)

// loginPageWait bounds an add-on's answer: the page waits for it, and root
// signs in there too.
const loginPageWait = 5 * time.Second

// loginPage is what the login page offers besides the root access token: the
// add-on's providers when one signs people in, else the server's own.
func (h *handler) loginPage(ctx context.Context) addon.LoginPage {
	if h.addOnAuthn != nil {
		page, err := auth.AskAddOn(ctx, cmp.Or(h.loginPageWait, loginPageWait), func(ctx context.Context) (addon.LoginPage, error) {
			return h.addOnAuthn.LoginPage(ctx), nil
		})
		if err != nil {
			zlog.Error().Err(err).Msg("the login page offers no providers: the add-on did not answer")
		}
		return page
	}
	page := addon.LoginPage{Google: h.googleClientID != "", GitHub: h.githubClientID != ""}
	for _, p := range h.oauth2Logins {
		page.Providers = append(page.Providers, addon.LoginProvider{ID: p.ID, Name: p.Name, IconURL: p.IconURL})
	}
	return page
}

// oauth2LoginViews are the sign-in buttons for the providers besides Google
// and GitHub; never null, so the login page can read it as a list.
func oauth2LoginViews(providers []addon.LoginProvider) []view.OAuth2LoginProvider {
	out := make([]view.OAuth2LoginProvider, len(providers))
	for i, p := range providers {
		out[i] = view.OAuth2LoginProvider{ID: p.ID, Name: p.Name, IconURL: p.IconURL}
	}
	return out
}

func (h *handler) oauth2Provider(id string) (OAuth2Login, bool) {
	for _, p := range h.oauth2Logins {
		if p.ID == id {
			return p, true
		}
	}
	return OAuth2Login{}, false
}

// oauth2CallbackPath is where provider id sends a sign-in back to, under the
// web app's origin.
func oauth2CallbackPath(id string) string { return "/api/v1/auth/oauth2/" + id + "/callback" }

// oauth2State names the provider a state token was made for, apart from
// Google's and GitHub's, whatever id the operator picks.
func oauth2State(id string) string { return "oauth2:" + id }

func (h *handler) oauth2Login() fiber.Handler {
	return func(c fiber.Ctx) error {
		p, ok := h.oauth2Provider(c.Params("id"))
		if !ok {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "no such sign-in provider"})
		}
		redirectURL := h.sanitizeRedirectURL(c.Query("redirect_url", h.basePath+"/"))
		state, err := h.startSignIn(c, redirectURL, oauth2State(p.ID))
		if err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to generate state"})
		}
		return c.Redirect().Status(fiber.StatusFound).To(p.Service.GetAuthURL(state, h.callbackURL(c, oauth2CallbackPath(p.ID))))
	}
}

// oauth2Callback signs in with the code the provider sent back. The state
// must be the one oauth2Login made for this provider, so a link that starts
// a sign-in somewhere else cannot finish one here.
func (h *handler) oauth2Callback() fiber.Handler {
	return func(c fiber.Ctx) error {
		p, ok := h.oauth2Provider(c.Params("id"))
		if !ok {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "no such sign-in provider"})
		}
		started, err := h.startedSignIn(c, oauth2State(p.ID))
		if err != nil {
			signInFailed(c, _methodOAuth2, p.ID, "state_expired")
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid state"})
		}
		ctx, cancel := newContext(c)
		defer cancel()

		user, err := p.Service.Exchange(ctx, c.Query("code"), h.callbackURL(c, oauth2CallbackPath(p.ID)))
		if errors.Is(err, auth.ErrEmailNotVerified) {
			signInFailed(c, _methodOAuth2, p.ID, "email_unverified")
			return h.refuseSignIn(c, "oauth2EmailUnverified")
		}
		if err != nil {
			signInFailed(c, _methodOAuth2, p.ID, "exchange_failed")
			zlog.Error().Err(err).Str("provider", p.ID).Msg("OAuth2 exchange failed")
			return sendError(c, err)
		}

		dbUser, err := h.crud.FindOrCreateUser(ctx, entity.FindOrCreateUserRequest{
			Email:        user.Email,
			Name:         user.Name,
			Picture:      user.Picture,
			SignUpRegion: started.signUpRegion,
		})
		if errors.Is(err, entity.ErrNoAccountInRegion) {
			signInFailed(c, _methodOAuth2, p.ID, "no_account_in_region")
			return h.refuseNoAccount(c, started)
		}
		if errors.Is(err, entity.ErrLicenseUserLimit) {
			signInFailed(c, _methodOAuth2, p.ID, "license_user_limit")
			return h.refuseSignIn(c, "licenseUserLimit")
		}
		if err != nil {
			signInFailed(c, _methodOAuth2, p.ID, "user_sync_failed")
			zlog.Error().Err(err).Str("provider", p.ID).Msg("Failed to sync OAuth2 user")
			return sendError(c, err)
		}

		userID := monoflake.ID(dbUser.User.ID).String()
		tokenString, err := h.tokenSvc.CreateToken(userID, user.Email, user.Name, dbUser.User.Picture)
		if err != nil {
			signInFailed(c, _methodOAuth2, p.ID, "token_sign_failed")
			zlog.Error().Err(err).Str("provider", p.ID).Msg("Failed to sign OAuth2 token")
			return sendError(c, err)
		}

		h.signIn(c, tokenString, dbUser.User.ID, _methodOAuth2, p.ID)
		return c.Redirect().Status(fiber.StatusFound).To(h.sanitizeRedirectURL(started.redirectURL))
	}
}

// sendError answers with the generic mapping of err.
func sendError(c fiber.Ctx, err error) error {
	c.Set(_headerContentType, _mimeJSON)
	e, status := mapper.FromErrorToHTTPResponse(err)
	return c.Status(status).Send(e)
}
