// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"net/url"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/gofiber/fiber/v3"
)

// _regionCookie is the region the person last signed up or in to, which the
// sign-up page starts on. It is on the whole domain, for every region's app to
// read, and holds nothing secret.
const _regionCookie = "agentrq_region"

const _regionCookieTTL = 365 * 24 * time.Hour

// startedSignIn is what a provider sign-in's state says it was started with.
type startedSignIn struct {
	redirectURL string
	// signUpRegion is this region when the person chose to sign up in it.
	signUpRegion string
	// expired is a state that no longer holds, so nobody knows which of the
	// two it was.
	expired bool
}

func (h *handler) currentRegions() entity.Regions {
	if h.regions == nil {
		return entity.Regions{}
	}
	return h.regions.Regions()
}

// regionAppURL is the web app's in a region. Every region is served under the
// same base path, which this server's own address has already.
func (h *handler) regionAppURL(id string) string {
	u := h.deployment.RegionAppURL(id)
	if u == "" || id == h.deployment.Region {
		return u
	}
	return u + h.basePath
}

// signUpState names the provider of a state token whose person chose to sign
// up in region, apart from that of a plain sign-in with it.
func signUpState(region, provider string) string { return "signUp:" + region + ":" + provider }

// startSignIn is the state a provider sign-in goes through the provider with.
// Only this server's own region counts as chosen: an account is made in no
// other from here.
func (h *handler) startSignIn(c fiber.Ctx, redirectURL, provider string) (string, error) {
	if region := h.currentRegions().Current; region != "" && c.Query("region") == region {
		h.rememberRegion(c)
		provider = signUpState(region, provider)
	}
	return h.tokenSvc.CreateOAuthStateToken(redirectURL, provider)
}

func (h *handler) startedSignIn(state, provider string) (startedSignIn, error) {
	if region := h.currentRegions().Current; region != "" {
		if to, err := h.tokenSvc.ValidateOAuthStateToken(state, signUpState(region, provider)); err == nil {
			return startedSignIn{redirectURL: to, signUpRegion: region}, nil
		}
	}
	to, err := h.tokenSvc.ValidateOAuthStateToken(state, provider)
	return startedSignIn{redirectURL: to, expired: err != nil}, err
}

// refuseNoAccount sends a sign-in with no account in this region back to the
// login page, which offers the other regions and a sign-up, keeping where the
// person was going.
func (h *handler) refuseNoAccount(c fiber.Ctx, s startedSignIn) error {
	if s.expired {
		return h.refuseSignIn(c, "signInExpired")
	}
	q := url.Values{"error": {"noAccountInRegion"}}
	if to := h.sanitizeRedirectURL(s.redirectURL); to != h.basePath+"/" {
		q.Set("redirect_url", to)
	}
	return c.Redirect().Status(fiber.StatusFound).To(h.basePath + "/login?" + q.Encode())
}

// rememberRegion keeps this server's region for the sign-up page of every
// region; it does nothing without regions.
func (h *handler) rememberRegion(c fiber.Ctx) {
	region := h.currentRegions().Current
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
