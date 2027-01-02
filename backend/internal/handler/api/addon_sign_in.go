// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

const errNoEmail err = "a person who signs in needs an email address"

// _localIdentity holds who the auth middleware let in.
const _localIdentity = "identity"

// _localNoAccount holds what is open to somebody it let in with no account of
// their own, nothing for anyone else.
const _localNoAccount = "no_account"

// SignedIn is who is signed in, in a request behind the auth middleware.
func SignedIn(c fiber.Ctx) auth.Identity {
	id, _ := c.Locals(_localIdentity).(auth.Identity)
	return id
}

// loginPageWait bounds an add-on's answer: the page waits for it, and root
// signs in there too.
const loginPageWait = 5 * time.Second

// loginPage is what the login page offers besides the root access token: the
// add-on's providers, and none without one.
func (h *handler) loginPage(ctx context.Context) addon.LoginPage {
	if h.addOnAuthn == nil {
		return addon.LoginPage{}
	}
	page, err := auth.AskAddOn(ctx, cmp.Or(h.loginPageWait, loginPageWait), func(ctx context.Context) (addon.LoginPage, error) {
		return h.addOnAuthn.LoginPage(ctx), nil
	})
	if err != nil {
		zlog.Error().Err(err).Msg("the login page offers no providers: the add-on did not answer")
	}
	return page
}

// oauth2LoginViews are the add-on's sign-in buttons for the providers besides
// Google and GitHub; never null, so the login page can read it as a list.
func oauth2LoginViews(providers []addon.LoginProvider) []view.OAuth2LoginProvider {
	out := make([]view.OAuth2LoginProvider, len(providers))
	for i, p := range providers {
		out[i] = view.OAuth2LoginProvider{ID: p.ID, Name: p.Name, IconURL: p.IconURL}
	}
	return out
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
	r.Get("/user", h.authMiddleware(), h.authzMiddleware(), h.getAuthenticatedUser()).Name(_routeNameAuthUser)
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

func (h *handler) addOnAccount(ctx context.Context, p addon.Person) (addon.User, error) {
	if strings.TrimSpace(p.Email) == "" {
		return addon.User{}, errNoEmail
	}
	rs, err := h.crud.FindOrCreateUser(ctx, mapper.FromAddOnPersonToFindOrCreateUserRequestEntity(p))
	switch {
	case errors.Is(err, entity.ErrRootAccountEmail):
		return addon.User{}, addon.ErrRootAccount
	case errors.Is(err, entity.ErrNoAccountInRegion):
		return addon.User{}, addon.ErrNoAccountInRegion
	case errors.Is(err, entity.ErrLicenseUserLimit):
		return addon.User{}, addon.ErrLicenseUserLimit
	case errors.Is(err, entity.ErrSignUpsOff):
		return addon.User{}, addon.ErrSignUpsOff
	case err != nil:
		return addon.User{}, err
	}
	return mapper.FromUserEntityToAddOnUser(rs.User), nil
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
	if rootaccount.IsEmail(account.Email) || rootaccount.IsEmail(s.User.Email) {
		return addon.ErrRootAccount
	}
	id := monoflake.ID(account.ID).String()
	worked, err := h.takenUp(ctx, c, auth.Identity{PersonID: id, Email: s.User.Email, Name: s.User.Name, Picture: s.User.Picture})
	if err != nil {
		return err
	}
	token, err := h.tokenSvc.CreateToken(id, worked, s.User.Email, s.User.Name, s.User.Picture)
	if err != nil {
		return err
	}
	h.signIn(c, token, account.ID, s.Method, s.Provider)
	return nil
}

// takenUp is the account who, signing in, works on: the one this browser keeps
// for them while they may, else the one they start on. No answer is an error,
// as at every other question about an account.
func (h *handler) takenUp(ctx context.Context, c fiber.Ctx, who auth.Identity) (string, error) {
	person := who.PersonID
	account, kept := h.chosenAccount(c, person)
	if kept {
		who.Account = otherThan(person, account)
		err := h.mayWorkOn(ctx, who)
		if !errors.Is(err, entity.ErrNotFound) && auth.AccountRefused(err) == "" {
			return h.takenAs(person, account, err)
		}
	} else if h.startsIn == nil {
		return person, nil
	}
	// A choice that no longer holds goes: kept, the first renewal would ask for
	// it again and be refused.
	who.Account = ""
	account, err := h.startingAccount(ctx, who)
	if err != nil {
		return h.takenAs(person, account, err)
	}
	return account, h.keepAccount(c, person, account)
}

// otherThan is account as an Identity holds it: "" for the person's own.
func otherThan(person, account string) string {
	if account == person {
		return ""
	}
	return account
}

// startingAccount is where the add-on starts who, and they may work: their own
// account with no add-on that says, also when it is none to work in.
func (h *handler) startingAccount(ctx context.Context, who auth.Identity) (string, error) {
	if h.startsIn == nil {
		return who.PersonID, nil
	}
	account, err := h.startsIn(ctx, who.PersonID)
	if err != nil {
		return account, err
	}
	who.Account = otherThan(who.PersonID, account)
	err = h.mayWorkOn(ctx, who)
	switch {
	case errors.Is(err, auth.ErrNoAccount):
		err = nil
	// The add-on's answer, not the person, is what is not there.
	case errors.Is(err, entity.ErrNotFound):
		err = fmt.Errorf("%w: it starts them on an account that is not there", auth.ErrUnavailable)
	}
	return account, err
}

// mayWorkOn is nil when who may work on the account they are on. Their own is
// asked about only where somebody may have none.
func (h *handler) mayWorkOn(ctx context.Context, who auth.Identity) error {
	if who.Account == "" {
		if h.addOnAuthn == nil || h.addOnAuthn.NoAccount == nil {
			return nil
		}
	} else if _, err := h.crud.FindUserByID(ctx, monoflake.IDFromBase62(who.Account).Int64()); err != nil {
		return err
	}
	return auth.AuthenticatorOr(h.authn, h.tokenSvc).Recheck(ctx, who)
}

// takenAs is the account a sign-in takes up after asking about account: the
// person's own when they are kept out altogether, as every request of the
// session is then refused all the same. Not where the add-on says where to
// start: kept out for a moment, the session would hold, on their own account,
// once they are let in again.
func (h *handler) takenAs(person, account string, err error) (string, error) {
	if h.startsIn == nil && errors.Is(err, addon.ErrNotSignedIn) {
		return person, nil
	}
	return account, err
}

// endSession signs out whoever is signed in. A public route has nobody in its
// locals, so the session says who.
func (h *handler) endSession(c fiber.Ctx) {
	if signedin.PersonID(c) == "" {
		who, err := auth.NewAuthenticator(h.tokenSvc).Authenticate(c.Context(), h.accessToken(c))
		if err != nil {
			h.clearSession(c)
			return
		}
		signedin.Set(c, who.PersonID, who.AccountID())
	}
	h.clearSession(c)
	h.crud.RecordSignIn(c.Context(), entity.RecordSignInRequest{UserID: monoflake.IDFromBase62(signedin.PersonID(c)).Int64(), SignOut: true})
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
