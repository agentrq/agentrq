// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"crypto/rand"
	"errors"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

// AdminOIDCCallbackPath is where the admins' provider sends a sign-in back
// to, under the web app's address.
const AdminOIDCCallbackPath = "/auth/admin/oidc/callback"

const (
	// _adminSignInCookie binds an admin sign-in to the browser it started in.
	_adminSignInCookie = "adm_signin"
	// _adminOIDCState names the state tokens of admin sign-ins, apart from
	// those of the users' providers.
	_adminOIDCState = "admin:oidc"
)

// registerAdminOIDCLoginRoutes adds the admins' sign-in, which needs no
// session. It is off while no root token is set: that token signs the
// sessions, so none could be opened.
func (h *handler) registerAdminOIDCLoginRoutes(r fiber.Router) {
	if h.appAdmins == nil {
		return
	}
	r.Get("/config", h.adminAuthConfig())
	r.Get("/oidc/login", h.adminOIDCLogin())
	r.Get("/oidc/callback", h.adminOIDCCallback())
}

// registerAdminUserRoutes adds who may sign in to the admin pages. Every
// admin sees it; only the superadmin changes it, the provider included, as
// whoever picks the provider can sign in as anyone on the list.
func (h *handler) registerAdminUserRoutes(r fiber.Router) {
	r.Get("/session", h.getAdminSession())
	if h.appAdmins == nil {
		return
	}
	r.Get("/admins", h.listAppAdmins())
	r.Post("/admins", superAdminOnly(audit.AdminUserCreate), h.createAppAdmin())
	r.Delete("/admins/:id", superAdminOnly(audit.AdminUserDelete), h.deleteAppAdmin())
	r.Get("/oidc", h.getAdminOIDC())
	r.Put("/oidc", superAdminOnly(audit.AdminOidcUpdate), h.updateAdminOIDC())
}

// adminAuthConfig is what the admin sign-in page offers.
func (h *handler) adminAuthConfig() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		if h.rootToken == "" {
			return c.Send(mapper.AdminSignInClosedHTTPResponse())
		}
		oidc, err := h.appAdmins.OIDC(c.Context())
		if err != nil {
			return appAdminError(c, err)
		}
		return c.Send(mapper.FromAdminOIDCEntityToAuthConfigHTTPResponse(oidc))
	}
}

func (h *handler) adminSignInCookiePath() string { return h.basePath + "/auth/admin/" }

func (h *handler) adminOIDCLogin() fiber.Handler {
	return func(c fiber.Ctx) error {
		if h.rootToken == "" {
			return h.refuseAdminSignIn(c, "adminOidcOff")
		}
		nonce := rand.Text()
		state, err := h.tokenSvc.CreateOAuthStateToken("/admin", boundTo(_adminOIDCState, nonce))
		if err != nil {
			return appAdminError(c, err)
		}
		to, err := h.appAdmins.SignInURL(c.Context(), state, h.callbackURL(c, AdminOIDCCallbackPath))
		if errors.Is(err, entity.ErrAdminOIDCOff) {
			return h.refuseAdminSignIn(c, "adminOidcOff")
		}
		if err != nil {
			return appAdminError(c, err)
		}
		c.Cookie(h.sessionCookie(c, _adminSignInCookie, nonce, time.Now().Add(_signInCookieTTL), h.adminSignInCookiePath()))
		return c.Redirect().Status(fiber.StatusFound).To(to)
	}
}

// adminOIDCCallback signs in the admin the provider sent back, if the
// sign-in started in this browser and the email is an active admin's.
func (h *handler) adminOIDCCallback() fiber.Handler {
	return func(c fiber.Ctx) error {
		startedWith := func(nonce string) (string, error) {
			return h.tokenSvc.ValidateOAuthStateToken(c.Query("state"), boundTo(_adminOIDCState, nonce))
		}
		nonce := auth.OwnCookie(cookieValues(c, _adminSignInCookie), startedWith)
		c.Cookie(h.sessionCookie(c, _adminSignInCookie, "", time.Now().Add(-time.Hour), h.adminSignInCookiePath()))
		if _, err := startedWith(nonce); err != nil {
			return h.failAdminSignIn(c, "state_expired", "adminStateExpired")
		}
		if h.rootToken == "" {
			return h.failAdminSignIn(c, "oidc_off", "adminOidcOff")
		}
		session, err := h.appAdmins.SignIn(c.Context(), entity.AdminSignInRequest{Code: c.Query("code"), CallbackURL: h.callbackURL(c, AdminOIDCCallbackPath)})
		switch {
		case errors.Is(err, entity.ErrAdminNotAllowed):
			return h.failAdminSignIn(c, "not_an_admin", "adminNotAllowed")
		case errors.Is(err, entity.ErrAdminEmailUnverified):
			return h.failAdminSignIn(c, "email_unverified", "oauth2EmailUnverified")
		case errors.Is(err, entity.ErrAdminOIDCOff):
			return h.failAdminSignIn(c, "oidc_off", "adminOidcOff")
		case err != nil:
			zlog.Error().Err(err).Msg("admin OIDC sign-in failed")
			return h.failAdminSignIn(c, "exchange_failed", "adminSignInFailed")
		}
		h.startAdminSession(c, session, _methodOIDC)
		return c.Redirect().Status(fiber.StatusFound).To(h.basePath + "/admin/hooks")
	}
}

// failAdminSignIn audits a sign-in refused for reason and sends it back.
func (h *handler) failAdminSignIn(c fiber.Ctx, reason, code string) error {
	auditFailedAs(c, audit.AdminLogin, audit.ActorSysAdmin, reason).Str("method", _methodOIDC).Msg("admin sign-in refused")
	return h.refuseAdminSignIn(c, code)
}

// refuseAdminSignIn sends a sign-in back to the admin login page, which shows
// the message for code: a fixed one, so a crafted link cannot put its own
// words on the page.
func (h *handler) refuseAdminSignIn(c fiber.Ctx, code string) error {
	return c.Redirect().Status(fiber.StatusFound).To(h.basePath + "/admin/login?error=" + code)
}

func (h *handler) getAdminSession() fiber.Handler {
	return func(c fiber.Ctx) error {
		id := signedin.PersonID(c)
		role, _ := c.Locals(_localAuditActor).(string)
		c.Set(_headerContentType, _mimeJSON)
		return c.Send(mapper.FromAdminSessionToHTTPResponse(id, role, h.addOns))
	}
}

func (h *handler) listAppAdmins() fiber.Handler {
	return func(c fiber.Ctx) error {
		ctx, cancel := newContext(c)
		defer cancel()
		admins, err := h.appAdmins.List(ctx)
		if err != nil {
			return appAdminError(c, err)
		}
		c.Set(_headerContentType, _mimeJSON)
		return c.Send(mapper.FromAppAdminEntitiesToHTTPResponse(admins))
	}
}

func (h *handler) createAppAdmin() fiber.Handler {
	return func(c fiber.Ctx) error {
		rq := mapper.FromHTTPRequestToCreateAppAdminRequestEntity(c)
		if rq == nil {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		ctx, cancel := newContext(c)
		defer cancel()
		admin, err := h.appAdmins.Create(ctx, *rq)
		if err != nil {
			return appAdminError(c, err)
		}
		c.Set(_headerContentType, _mimeJSON)
		return c.Status(fiber.StatusCreated).Send(mapper.FromAppAdminEntityToHTTPResponse(admin))
	}
}

func (h *handler) deleteAppAdmin() fiber.Handler {
	return func(c fiber.Ctx) error {
		ctx, cancel := newContext(c)
		defer cancel()
		if err := h.appAdmins.Delete(ctx, entity.DeleteAppAdminRequest{ID: monoflake.IDFromBase62(c.Params("id")).Int64()}); err != nil {
			return appAdminError(c, err)
		}
		return c.SendStatus(fiber.StatusNoContent)
	}
}

func (h *handler) getAdminOIDC() fiber.Handler {
	return func(c fiber.Ctx) error {
		ctx, cancel := newContext(c)
		defer cancel()
		oidc, err := h.appAdmins.OIDC(ctx)
		if err != nil {
			return appAdminError(c, err)
		}
		return h.sendAdminOIDC(c, oidc)
	}
}

func (h *handler) updateAdminOIDC() fiber.Handler {
	return func(c fiber.Ctx) error {
		rq := mapper.FromHTTPRequestToUpdateAdminOIDCRequestEntity(c)
		if rq == nil {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		ctx, cancel := newContext(c)
		defer cancel()
		oidc, err := h.appAdmins.UpdateOIDC(ctx, *rq)
		if err != nil {
			return appAdminError(c, err)
		}
		return h.sendAdminOIDC(c, oidc)
	}
}

func (h *handler) sendAdminOIDC(c fiber.Ctx, oidc *entity.AdminOIDC) error {
	urls := h.deployment.SignInURLs()
	for i := range urls {
		urls[i] += AdminOIDCCallbackPath
	}
	c.Set(_headerContentType, _mimeJSON)
	return c.Send(mapper.FromAdminOIDCEntityToHTTPResponse(oidc, urls))
}

// appAdminError answers err with its status, logging one that is the
// server's own.
func appAdminError(c fiber.Ctx, err error) error {
	b, status := mapper.FromErrorToHTTPResponse(err)
	if status >= fiber.StatusInternalServerError {
		zlog.Error().Err(err).Msg("app admins")
	}
	c.Set(_headerContentType, _mimeJSON)
	return c.Status(status).Send(b)
}
