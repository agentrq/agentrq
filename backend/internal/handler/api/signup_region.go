// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"net/url"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/gofiber/fiber/v3"
)

// _regionCookie is the region the person last signed up or in to, which the
// sign-up page starts on. It is on the whole domain, for every region's app to
// read, and holds nothing secret.
const _regionCookie = "agentrq_region"

const _regionCookieTTL = 365 * 24 * time.Hour

// _signInCookie binds a provider sign-in to the browser that started it. It
// outlives the state token, which is what limits how long a sign-in may take.
const (
	_signInCookie    = "agentrq_signin"
	_signInCookieTTL = 10 * time.Minute
)

// startedSignIn is what a provider sign-in's state says it was started with.
type startedSignIn struct {
	redirectURL string
	// signUpRegion is this region when the person chose to sign up in it.
	signUpRegion string
}

func (h *handler) currentRegions() entity.Regions {
	if h.regions == nil {
		return entity.Regions{}
	}
	return h.regions.Regions()
}

// accountRegion is the region a signed-in account is in: this server's, as
// every region has accounts of its own, at its own host. Nil without regions,
// or before the list naming this server's is saved.
func (h *handler) accountRegion() *view.Region {
	regions := h.currentRegions()
	own := func(string) string { return h.deployment.OwnAppURL() }
	for _, r := range regions.List {
		if r.ID == regions.Current {
			v := mapper.FromRegionEntityToView(r, own)
			return &v
		}
	}
	return nil
}

// appOrigins are the origins of this server's web app, which a link to one of
// its pages may start with; never nil, and never another region's.
func (h *handler) appOrigins() []string {
	return append([]string{}, h.deployment.AppOrigins()...)
}

// signUpState names the provider of a state token whose person chose to sign
// up in region, apart from that of a plain sign-in with it.
func signUpState(region, provider string) string { return "signUp:" + region + ":" + provider }

// startSignIn is the state a provider sign-in goes through the provider with.
// Only this server's own region counts as chosen: an account is made in no
// other from here. The state is bound to this browser by a cookie, so that a
// sign-in finishes only where it started.
func (h *handler) startSignIn(c fiber.Ctx, redirectURL, provider string) (string, error) {
	if region := h.deployment.Region; region != "" && c.Query("region") == region {
		h.rememberRegion(c)
		provider = signUpState(region, provider)
	}
	nonce := rand.Text()
	c.Cookie(h.sessionCookie(c, _signInCookie, nonce, time.Now().Add(_signInCookieTTL), h.signInCookiePath()))
	return h.tokenSvc.CreateOAuthStateToken(redirectURL, boundTo(provider, nonce))
}

// startedSignIn is what the sign-in c finishes was started with: its state
// must be one startSignIn made in this browser. Without that check anyone
// could finish their own sign-in in someone else's browser, and sign them in
// as themselves. The cookie is spent either way.
func (h *handler) startedSignIn(c fiber.Ctx, provider string) (startedSignIn, error) {
	// No cookie reads as "", which no state is bound to.
	nonce := c.Cookies(_signInCookie)
	c.Cookie(h.sessionCookie(c, _signInCookie, "", time.Now().Add(-time.Hour), h.signInCookiePath()))
	state := c.Query("state")
	if region := h.deployment.Region; region != "" {
		if to, err := h.tokenSvc.ValidateOAuthStateToken(state, boundTo(signUpState(region, provider), nonce)); err == nil {
			return startedSignIn{redirectURL: to, signUpRegion: region}, nil
		}
	}
	to, err := h.tokenSvc.ValidateOAuthStateToken(state, boundTo(provider, nonce))
	return startedSignIn{redirectURL: to}, err
}

// boundTo is the audience of a state token for provider, made in the browser
// holding nonce. The state passes through the provider, so it carries a hash
// of the nonce rather than the nonce.
func boundTo(provider, nonce string) string {
	sum := sha256.Sum256([]byte(nonce))
	return provider + "#" + base64.RawURLEncoding.EncodeToString(sum[:])
}

// signInCookiePath scopes the sign-in cookie to the routes a provider sends
// a sign-in back to.
func (h *handler) signInCookiePath() string {
	return h.basePath + _routeBasePath + "/auth/"
}

// callbackURL is where a provider sends a sign-in started at c back to, at
// path: in the home region, the address it started at, whose cookies are the
// ones its app sends. A desktop app or extension left at the address with no
// region then sees the session it signed in to. None at BaseURL's host and
// anywhere else, so the provider keeps the callback it was made with, the one
// the admin registered first.
func (h *handler) callbackURL(c fiber.Ctx, path string) string {
	origin := h.deployment.SignInOrigin(c.Host())
	if origin == "" || origin == h.deployment.AppOrigins()[0] {
		return ""
	}
	return origin + h.deployment.BasePath + path
}

// refuseNoAccount sends a sign-in with no account in this region back to the
// login page, which offers the other regions and a sign-up, keeping where the
// person was going.
func (h *handler) refuseNoAccount(c fiber.Ctx, s startedSignIn) error {
	q := url.Values{"error": {"noAccountInRegion"}}
	if to := h.sanitizeRedirectURL(s.redirectURL); to != h.basePath+"/" {
		q.Set("redirect_url", to)
	}
	return c.Redirect().Status(fiber.StatusFound).To(h.basePath + "/login?" + q.Encode())
}

// rememberRegion keeps this server's region for the sign-up page of every
// region; it does nothing without regions.
func (h *handler) rememberRegion(c fiber.Ctx) {
	region := h.deployment.Region
	if region == "" {
		return
	}
	cookie := &fiber.Cookie{
		Name:     _regionCookie,
		Value:    region,
		Expires:  time.Now().Add(_regionCookieTTL),
		Secure:   h.cookieSecure,
		SameSite: "Lax",
		Path:     "/",
	}
	if h.cookieDomain() && h.cookieHostInDomain(c) {
		cookie.Domain = "." + h.domain
	}
	c.Cookie(cookie)
}
