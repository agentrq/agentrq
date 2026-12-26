// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/hosts"
	"github.com/gofiber/fiber/v3"
)

// testNonce is the sign-in cookie the test requests carry, as a browser that
// started the sign-in would.
const testNonce = "test-nonce"

// startedHere is the audience a state for provider has when the sign-in was
// started in the test requests' browser.
func startedHere(provider string) string { return boundTo(provider, testNonce) }

// withSignInCookie is req from the browser that started the test sign-ins.
func withSignInCookie(req *http.Request) *http.Request {
	req.AddCookie(&http.Cookie{Name: _signInCookie, Value: testNonce})
	return req
}

// signInCookieOf is the sign-in cookie resp sets, nil for none.
func signInCookieOf(resp *http.Response) *http.Cookie {
	for _, c := range resp.Cookies() {
		if c.Name == _signInCookie {
			return c
		}
	}
	return nil
}

// unboundState is the state a login sent the provider, with the binding to
// the sign-in cookie it set taken out: what a fake token service made it from.
// It fails the test when the state is not bound to that cookie.
func unboundState(t *testing.T, resp *http.Response) string {
	t.Helper()
	// Read as text: the fake token services put the audience in the state as
	// it is, and its '#' would read as a fragment.
	_, state, ok := strings.Cut(resp.Header.Get("Location"), "state=")
	if !ok {
		t.Fatalf("Location %q has no state", resp.Header.Get("Location"))
	}
	cookie := signInCookieOf(resp)
	if cookie == nil || cookie.Value == "" || cookie.MaxAge < 0 {
		t.Fatalf("login set no sign-in cookie: %q", resp.Header.Values("Set-Cookie"))
	}
	bound := boundTo("", cookie.Value)
	if !strings.Contains(state, bound) {
		t.Fatalf("state %q is not bound to the sign-in cookie", state)
	}
	return strings.Replace(state, bound, "", 1)
}

// acme is the one provider of the sign-in add-on these tests stand in for.
const acme = "addon:acme"

// providerRoutes are the routes an add-on signs people in with acme on, made
// of what the server gives it: acme answers that person has signed in.
func providerRoutes(in addon.SignIn, person addon.Person) func(fiber.Router) {
	return func(r fiber.Router) {
		refuse := func(c fiber.Ctx, reason, code, to string) error {
			return in.Refuse(c, addon.SignInRefusal{Method: "oauth2", Provider: "acme", Reason: reason, Code: code, RedirectURL: to})
		}
		r.Get("/acme/login", func(c fiber.Ctx) error {
			state, err := in.Begin(c, "acme")
			if err != nil {
				return c.SendStatus(http.StatusInternalServerError)
			}
			return c.Redirect().Status(http.StatusFound).To("https://acme.example/authorize?redirect_uri=" + url.QueryEscape(in.CallbackURL(c, "/acme/callback")) + "&state=" + state)
		})
		r.Get("/acme/callback", func(c fiber.Ctx) error {
			started, err := in.Finish(c, "acme")
			if err != nil {
				return refuse(c, "state_expired", "signInExpired", "")
			}
			person := person
			person.SignUpRegion = started.SignUpRegion
			user, err := in.Account(c.Context(), person)
			if errors.Is(err, addon.ErrNoAccountInRegion) {
				return refuse(c, "no_account_in_region", "noAccountInRegion", started.RedirectURL)
			}
			if err != nil {
				return c.SendStatus(http.StatusInternalServerError)
			}
			if err := in.Start(c, addon.NewSession{User: user, Method: "oauth2", Provider: "acme"}); err != nil {
				return c.SendStatus(http.StatusInternalServerError)
			}
			return c.Redirect().Status(http.StatusFound).To(started.RedirectURL)
		})
	}
}

// providerApp is h with that add-on signing people in.
func providerApp(h *handler) *fiber.App {
	h.addOnAuthn = &addon.Authn{}
	h.addOnAuthn.Routes = providerRoutes(h.SignIn(), addon.Person{Email: "a@b.com", Name: "Ada"})
	return authPathApp(h)
}

// providerSignInApp is that app for a server with no regions on example.com,
// minting real state tokens.
func providerSignInApp(basePath string) (*fiber.App, *authPathCrud) {
	ctrl := &authPathCrud{}
	tokens := &authPathTokens{TokenService: auth.NewTokenService(auth.TokenConfig{APISecret: "a", MCPSecret: "m"})}
	return providerApp(&handler{
		tokenSvc: &realStateTokens{tokens}, crud: ctrl, basePath: basePath,
		domain: "example.com", cookieSecure: true,
		deployment: hosts.Deployment{Domain: "example.com", BaseURL: "https://app.example.com" + basePath},
	}), ctrl
}

// realStateTokens is authPathTokens with real state tokens.
type realStateTokens struct{ *authPathTokens }

func (r *realStateTokens) CreateOAuthStateToken(redirectURL, provider string) (string, error) {
	return r.authPathTokens.TokenService.CreateOAuthStateToken(redirectURL, provider)
}

func (r *realStateTokens) ValidateOAuthStateToken(tokenStr, provider string) (string, error) {
	return r.authPathTokens.TokenService.ValidateOAuthStateToken(tokenStr, provider)
}

// startSignInAt starts a sign-in with acme, returning its state and the
// sign-in cookie it set.
func startSignInAt(t *testing.T, app *fiber.App, basePath string) (string, *http.Cookie) {
	t.Helper()
	resp, err := app.Test(httptest.NewRequest(http.MethodGet, "https://app.example.com/auth/acme/login?redirect_url="+url.QueryEscape(basePath+"/after"), nil))
	if err != nil {
		t.Fatal(err)
	}
	_, state, _ := strings.Cut(resp.Header.Get("Location"), "state=")
	cookie := signInCookieOf(resp)
	if state == "" || cookie == nil {
		t.Fatalf("login sent %q and set %q", resp.Header.Get("Location"), resp.Header.Values("Set-Cookie"))
	}
	return state, cookie
}

func TestASignInCookieIsSetForTheCallbacksAlone(t *testing.T) {
	for _, basePath := range []string{"", "/base"} {
		app, _ := providerSignInApp(basePath)
		_, c := startSignInAt(t, app, basePath)
		if c.Value == "" || c.Path != basePath+"/api/v1/auth/" || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode ||
			c.Domain != ".example.com" || !c.Expires.After(time.Now().Add(5*time.Minute)) {
			t.Errorf("%q: sign-in cookie %+v", basePath, c)
		}
	}
	// Each sign-in gets a nonce of its own.
	app, _ := providerSignInApp("")
	_, a := startSignInAt(t, app, "")
	if _, b := startSignInAt(t, app, ""); a.Value == b.Value {
		t.Error("two sign-ins got the same nonce")
	}
}

// Login CSRF: someone starts a sign-in with their own account and sends the
// callback to another person. Their browser holds no sign-in cookie, or one of
// a sign-in of its own, and is signed in as nobody.
func TestASignInFinishesOnlyInTheBrowserThatStartedIt(t *testing.T) {
	for name, cookie := range map[string]*http.Cookie{
		"no cookie":         nil,
		"an empty one":      {Name: _signInCookie, Value: ""},
		"its own sign-in's": {Name: _signInCookie, Value: "another-nonce"},
	} {
		app, ctrl := providerSignInApp("")
		state, _ := startSignInAt(t, app, "")
		req := httptest.NewRequest(http.MethodGet, "https://app.example.com/auth/acme/callback?code=c&state="+url.QueryEscape(state), nil)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		if ctrl.sawEmail != "" || sessionAt(resp) != nil {
			t.Errorf("%s: signed in as %q", name, ctrl.sawEmail)
		}
		if resp.Header.Get("Location") != "/login?error=signInExpired" {
			t.Errorf("%s: to %q", name, resp.Header.Get("Location"))
		}
	}
}

func TestASignInSpendsItsCookie(t *testing.T) {
	app, ctrl := providerSignInApp("/base")
	state, cookie := startSignInAt(t, app, "/base")
	req := httptest.NewRequest(http.MethodGet, "https://app.example.com/auth/acme/callback?code=c&state="+url.QueryEscape(state), nil)
	req.AddCookie(cookie)
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	if ctrl.sawEmail != "a@b.com" || sessionAt(resp) == nil || resp.Header.Get("Location") != "/base/after" {
		t.Fatalf("signed in as %q, to %q", ctrl.sawEmail, resp.Header.Get("Location"))
	}
	if c := signInCookieOf(resp); c == nil || c.Value != "" || !c.Expires.Before(time.Now()) || c.Path != "/base/api/v1/auth/" || c.Domain != ".example.com" {
		t.Errorf("sign-in cookie left as %+v, want it expired", c)
	}
}

// A sign-in returns to the app's root under its base path when it was started
// with nowhere to go, and keeps a place on this server.
func TestASignInKeepsWhereThePersonWasGoing(t *testing.T) {
	for query, want := range map[string]string{
		"":                                    "/agentrq/",
		"?redirect_url=/workspaces":           "/workspaces",
		"?redirect_url=%2F%09%2Fevil.com":     "/agentrq/",
		"?redirect_url=https://evil.example/": "/agentrq/",
	} {
		app := providerApp(&handler{tokenSvc: &authPathTokens{}, basePath: "/agentrq"})
		resp, _ := errPathDo(t, app, http.MethodGet, "/auth/acme/login"+query, "")
		if got := unboundState(t, resp); got != acme+":"+want {
			t.Errorf("%q: state %q, want to go to %q", query, got, want)
		}
	}
	app := providerApp(&handler{tokenSvc: &authPathTokens{stateErr: errors.New("no key")}})
	if resp, _ := errPathDo(t, app, http.MethodGet, "/auth/acme/login", ""); resp.StatusCode != http.StatusInternalServerError {
		t.Errorf("no state can be made: %d", resp.StatusCode)
	}
}

// The session is the account's, with its picture, and both halves of it.
func TestASignInStartsTheAccountsSession(t *testing.T) {
	trail := captureAudit(t)
	tokens := &authPathTokens{}
	app := providerApp(&handler{tokenSvc: tokens, crud: &authPathCrud{}})
	resp, _ := errPathDo(t, app, http.MethodGet, "/auth/acme/callback?code=c&state="+url.QueryEscape(startedHere(acme)+":/workspaces"), "")
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/workspaces" {
		t.Fatalf("%d to %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if cookies := setCookies(resp); !strings.Contains(cookies, "at=access-token") || !strings.Contains(cookies, "rt=refresh-token") {
		t.Errorf("Set-Cookie = %s, want both halves of a session", cookies)
	}
	if want := "https://cdn.example/avatars/u-7/abc.png"; tokens.sawPicture != want {
		t.Errorf("the session's picture is %q, want the account's %q", tokens.sawPicture, want)
	}
	trail.one(map[string]any{"action": "auth.login", "method": "oauth2", "provider": "acme", "outcome": "success", "user_id": "00000000007"})
	trail.never("a@b.com", "Ada")
}

// A sign-in that fails starts no session, and its audit line names nobody.
func TestARefusedSignInIsAuditedAndSetsNoSession(t *testing.T) {
	trail := captureAudit(t)
	app := providerApp(&handler{tokenSvc: &authPathTokens{}, crud: &authPathCrud{}})
	resp, _ := errPathDo(t, app, http.MethodGet, "/auth/acme/callback?code=c&state="+url.QueryEscape("addon:okta:/"), "")
	if resp.Header.Get("Location") != "/login?error=signInExpired" || strings.Contains(setCookies(resp), "at=") {
		t.Errorf("another provider's state: to %q, %s", resp.Header.Get("Location"), setCookies(resp))
	}
	trail.one(map[string]any{"action": "auth.login", "method": "oauth2", "provider": "acme", "outcome": "failure", "reason": "state_expired"})
	trail.never("a@b.com", "Ada")
}
