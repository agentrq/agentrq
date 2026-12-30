// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

// bothOrders are a Cookie header with this server's value of name before the
// one a server on the parent domain set, and after it.
func bothOrders(name, own, other string) map[string]string {
	return map[string]string{
		"the other server's first": name + "=" + other + "; " + name + "=" + own,
		"this server's first":      name + "=" + own + "; " + name + "=" + other,
	}
}

func TestAProviderSignInBesideOneOnTheParentDomain(t *testing.T) {
	for order := range bothOrders(_signInCookie, "", "") {
		app, ctrl := providerSignInApp("")
		state, own := startSignInAt(t, app, "")
		req := httptest.NewRequest(http.MethodGet, "https://app.example.com/auth/acme/callback?code=c&state="+url.QueryEscape(state), nil)
		req.Header.Set("Cookie", bothOrders(_signInCookie, own.Value, "another-nonce")[order])
		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		if ctrl.sawEmail != "a@b.com" || sessionAt(resp) == nil {
			t.Errorf("%s: signed in as %q, to %q", order, ctrl.sawEmail, resp.Header.Get("Location"))
		}
	}
}

func TestAnAdminProviderSignInBesideOneOnTheParentDomain(t *testing.T) {
	for order := range bothOrders(_adminSignInCookie, "", "") {
		app, _ := appAdminsApp(&fakeAppAdmins{signInID: 41})
		state, own := startAdminSignIn(t, app)
		resp, _ := adminRequest(t, app, "GET", "/auth/admin/oidc/callback?code=good&state="+url.QueryEscape(state), "",
			map[string]string{"Cookie": bothOrders(_adminSignInCookie, own.Value, "another-nonce")[order]})
		if adminCookie(resp) == nil {
			t.Errorf("%s: sent to %q with no session", order, resp.Header.Get("Location"))
		}
	}
}

func TestAnAdminSessionBesideOneOnTheParentDomain(t *testing.T) {
	signIn := func(rootToken string) (*fiber.App, string) {
		app := adminApp(rootToken)
		resp, body := adminLogin(t, app, rootToken, nil)
		c := adminCookie(resp)
		if c == nil {
			t.Fatalf("login answered %d %s", resp.StatusCode, body)
		}
		return app, c.Value
	}
	app, own := signIn("this-servers-own-root-token-0000000000")
	_, other := signIn("the-parent-servers-root-token-00000000")

	for order, cookies := range bothOrders(_adminCookie, own, other) {
		if resp, body := adminRequest(t, app, "GET", "/admin/v1/session", "", map[string]string{"Cookie": cookies}); resp.StatusCode != http.StatusOK {
			t.Errorf("%s: %d %s", order, resp.StatusCode, body)
		}
	}
	if resp, _ := adminRequest(t, app, "GET", "/admin/v1/session", "", map[string]string{"Cookie": _adminCookie + "=" + other}); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("the other server's session alone: %d", resp.StatusCode)
	}
}

// parentDomainApp is a server on example.com, and the Cookie headers of its
// own session and of one another server's keys signed.
func parentDomainApp(t *testing.T) (app *fiber.App, h *handler, own, other map[string]string) {
	t.Helper()
	tokens := func(secret string) auth.TokenService {
		return auth.NewTokenService(auth.TokenConfig{APISecret: secret, MCPSecret: secret})
	}
	mint := func(s auth.TokenService) map[string]string {
		at, err := s.CreateToken("00000000003", "00000000003", "a@b.com", "Ada", "")
		if err != nil {
			t.Fatal(err)
		}
		rt, err := s.CreateRefreshToken("00000000003")
		if err != nil {
			t.Fatal(err)
		}
		return map[string]string{_accessCookie: at, _refreshCookie: rt}
	}
	h = &handler{tokenSvc: tokens("own"), crud: &authPathCrud{}, domain: "example.com", cookieSecure: true}
	return authPathApp(h), h, mint(h.tokenSvc), mint(tokens("other"))
}

// Another site's form is one that carries no cookie of this server's: a parent
// domain's session does not let one remove them.
func TestAnotherServersCookieDoesNotEndTheSession(t *testing.T) {
	app, _, own, other := parentDomainApp(t)
	for _, path := range []string{"/auth/refresh", "/auth/logout"} {
		for name, c := range map[string]struct {
			cookie  string
			removes bool
		}{
			"the other server's alone": {_accessCookie + "=" + other[_accessCookie] + "; " + _refreshCookie + "=" + other[_refreshCookie], false},
			"its own access cookie":    {_accessCookie + "=" + own[_accessCookie], true},
			"its own refresh cookie":   {_refreshCookie + "=" + own[_refreshCookie], true},
		} {
			// A sign-out reads who it signs out, a refresh with a good cookie
			// reads the account: neither matters here.
			if path == "/auth/refresh" && c.removes {
				continue
			}
			req := httptest.NewRequest(http.MethodPost, "https://app.example.com"+path, nil)
			req.Header.Set("Origin", "https://example.com")
			req.Header.Set("Sec-Fetch-Site", "same-site")
			req.Header.Set("Cookie", c.cookie)
			resp, err := app.Test(req)
			if err != nil {
				t.Fatal(err)
			}
			if got := len(resp.Cookies()) > 0; got != c.removes {
				t.Errorf("%s with %s: set %q", path, name, resp.Header.Values("Set-Cookie"))
			}
		}
	}
}

// An add-on that cannot say who this server's session is answers 503, not 401,
// also beside another server's cookie.
func TestAnAddOnNotAnsweringIsNotSignedOutBesideAnotherServer(t *testing.T) {
	_, h, own, other := parentDomainApp(t)
	h.authn = auth.NewAddOnAuthenticator(h.tokenSvc, 0, func(context.Context, string) (auth.Identity, error) {
		return auth.Identity{}, errors.New("down")
	}, nil)
	app := fiber.New()
	app.Get("/x", h.authMiddleware(), func(c fiber.Ctx) error { return c.SendStatus(http.StatusOK) })
	for order, cookies := range bothOrders(_accessCookie, own[_accessCookie], other[_accessCookie]) {
		req := httptest.NewRequest(http.MethodGet, "/x", nil)
		req.Header.Set("Cookie", cookies)
		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusServiceUnavailable {
			t.Errorf("%s: %d", order, resp.StatusCode)
		}
	}
}
