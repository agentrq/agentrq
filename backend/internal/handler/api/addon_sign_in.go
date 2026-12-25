// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

const errNoEmail err = "a person who signs in needs an email address"

// _localIdentity holds who the auth middleware let in.
const _localIdentity = "identity"

// SignedIn is who is signed in, in a request behind the auth middleware.
func SignedIn(c fiber.Ctx) auth.Identity {
	id, _ := c.Locals(_localIdentity).(auth.Identity)
	return id
}

// AddOnSignIn is what an add-on that signs people in is given of the server's
// own sign-in: the handler New returns is one.
type AddOnSignIn interface {
	// SignIn is addon.Host.SignIn, but for Authenticate.
	SignIn() addon.SignIn
}

func (h *handler) SignIn() addon.SignIn {
	return addon.SignIn{
		Begin:       h.beginAddOnSignIn,
		Finish:      h.finishAddOnSignIn,
		RedirectURL: h.sanitizeRedirectURL,
		CallbackURL: h.addOnCallbackURL,
		Account:     h.addOnAccount,
		Start:       h.startAddOnSession,
		Refresh:     h.renewSession,
		End:         h.endSession,
		Refuse:      h.refuseAddOnSignIn,
	}
}

// registerAddOnAuthRoutes adds the public routes of the add-on that signs
// people in. Fiber matches in order, so the server's own under /auth, the
// signed-in ones too, come first and stay the server's.
func (h *handler) registerAddOnAuthRoutes(r fiber.Router) {
	r.Get("/user", h.authMiddleware(), h.getAuthenticatedUser())
	// Open to all, so the cookies always go: of a person the add-on refuses or
	// cannot answer about, and of one whose access token has expired.
	// But not to another site's form, which carries no cookie and would still
	// remove them. A form always names its content type and the app's request
	// has none; Sec-Fetch-Site is not sent over plain HTTP.
	r.Post("/logout", func(c fiber.Ctx) error {
		if c.Get(fiber.HeaderContentType) != "" {
			return c.SendStatus(fiber.StatusForbidden)
		}
		return c.Next()
	}, h.logout())
	// What the add-on changes is audited as the person's, from their address.
	r.Use(func(c fiber.Ctx) error {
		c.SetContext(audit.ContextWithClient(c.Context(), auditClient(c)))
		return c.Next()
	})
	h.addOnAuthn.Routes(r)
}

// addOnState names an add-on's provider in a state token, apart from every
// state the server makes for itself.
func addOnState(provider string) string { return "addon:" + provider }

func (h *handler) beginAddOnSignIn(c fiber.Ctx, provider string) (string, error) {
	return h.startSignIn(c, h.sanitizeRedirectURL(c.Query("redirect_url", h.basePath+"/")), addOnState(provider))
}

func (h *handler) finishAddOnSignIn(c fiber.Ctx, provider string) (addon.StartedSignIn, error) {
	started, err := h.startedSignIn(c, addOnState(provider))
	if err != nil {
		return addon.StartedSignIn{}, addon.ErrSignInExpired
	}
	return addon.StartedSignIn{RedirectURL: h.sanitizeRedirectURL(started.redirectURL), SignUpRegion: started.signUpRegion}, nil
}

func (h *handler) addOnCallbackURL(c fiber.Ctx, path string) string {
	path = _routeBasePath + "/auth" + path
	if u := h.callbackURL(c, path); u != "" {
		return u
	}
	return h.baseURL + path
}

// isRootEmail is whether email is root's, however it is written.
func isRootEmail(email string) bool {
	return strings.EqualFold(strings.TrimSpace(email), auth.RootEmail)
}

func (h *handler) addOnAccount(ctx context.Context, p addon.Person) (addon.User, error) {
	if strings.TrimSpace(p.Email) == "" {
		return addon.User{}, errNoEmail
	}
	if isRootEmail(p.Email) {
		return addon.User{}, addon.ErrRootAccount
	}
	rs, err := h.crud.FindOrCreateUser(ctx, entity.FindOrCreateUserRequest{
		Email: p.Email, Name: p.Name, Picture: p.Picture, SignUpRegion: p.SignUpRegion,
	})
	switch {
	case errors.Is(err, entity.ErrNoAccountInRegion):
		return addon.User{}, addon.ErrNoAccountInRegion
	case errors.Is(err, entity.ErrLicenseUserLimit):
		return addon.User{}, addon.ErrLicenseUserLimit
	case err != nil:
		return addon.User{}, err
	}
	return addon.User{ID: rs.User.ID, Name: rs.User.Name, Email: rs.User.Email, Picture: rs.User.Picture}, nil
}

// startAddOnSession refuses root by the account's address and by the one the
// session is to carry: a session with root's address is root's.
func (h *handler) startAddOnSession(c fiber.Ctx, s addon.NewSession) error {
	ctx, cancel := newContext(c)
	defer cancel()
	account, err := h.crud.FindUserByID(ctx, s.User.ID)
	if errors.Is(err, entity.ErrNotFound) {
		return addon.ErrNotFound
	}
	if err != nil {
		return err
	}
	if isRootEmail(account.Email) || isRootEmail(s.User.Email) {
		return addon.ErrRootAccount
	}
	token, err := h.tokenSvc.CreateToken(monoflake.ID(account.ID).String(), s.User.Email, s.User.Name, s.User.Picture)
	if err != nil {
		return err
	}
	h.signIn(c, token, account.ID, s.Method, s.Provider)
	return nil
}

// endSession signs out whoever is signed in. A public route has nobody in its
// locals, so the session says who.
func (h *handler) endSession(c fiber.Ctx) {
	if id, _ := c.Locals("user_id").(string); id == "" {
		who, err := auth.NewAuthenticator(h.tokenSvc).Authenticate(c.Context(), c.Cookies(_accessCookie))
		if err != nil {
			h.clearSession(c)
			return
		}
		c.Locals("user_id", who.UserID)
	}
	h.clearSession(c)
	h.crud.RecordSignIn(c.Context(), entity.RecordSignInRequest{UserID: sessionUser(c), SignOut: true})
	auditOK(c, audit.AuthLogout).Msg("signed out")
}

func (h *handler) refuseAddOnSignIn(c fiber.Ctx, r addon.SignInRefusal) error {
	signInFailed(c, r.Method, r.Provider, r.Reason)
	return h.toLoginPage(c, r.Code, r.RedirectURL)
}

// toLoginPage sends a person back to the login page, which shows the message
// for code, keeping where they were going.
func (h *handler) toLoginPage(c fiber.Ctx, code, redirectURL string) error {
	q := url.Values{"error": {code}}
	if redirectURL != "" {
		if to := h.sanitizeRedirectURL(redirectURL); to != h.basePath+"/" {
			q.Set("redirect_url", to)
		}
	}
	return c.Redirect().Status(fiber.StatusFound).To(h.basePath + "/login?" + q.Encode())
}
