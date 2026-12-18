// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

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

// providerSignInApp is the sign-in routes of a server with no regions on example.com,
// minting real state tokens, with google, github and an added provider.
func providerSignInApp(basePath string) (*fiber.App, *authPathCrud) {
	ctrl := &authPathCrud{}
	provider := &mockAuthService{exchangeFunc: func(context.Context, string) (*auth.User, error) {
		return &auth.User{Sub: "s1", Email: "a@b.com", Name: "Ada"}, nil
	}}
	tokens := &authPathTokens{TokenService: auth.NewTokenService(auth.TokenConfig{APISecret: "a", MCPSecret: "m"})}
	return authPathApp(&handler{
		tokenSvc: &realStateTokens{tokens}, crud: ctrl, basePath: basePath,
		auth: provider, googleClientID: "id", githubAuth: provider, githubClientID: "id",
		oauth2Logins: []OAuth2Login{{ID: "gitlab", Name: "GitLab", Service: provider}},
		domain:       "example.com", cookieSecure: true,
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

// startSignInAt starts a sign-in with path's provider, returning its state and
// the sign-in cookie it set.
func startSignInAt(t *testing.T, app *fiber.App, basePath, path string) (string, *http.Cookie) {
	t.Helper()
	resp, err := app.Test(httptest.NewRequest(http.MethodGet, "https://app.example.com/auth/"+path+"/login?redirect_url="+url.QueryEscape(basePath+"/after"), nil))
	if err != nil {
		t.Fatal(err)
	}
	_, state, _ := strings.Cut(resp.Header.Get("Location"), "state=")
	state, _ = url.QueryUnescape(strings.SplitN(state, "&", 2)[0])
	cookie := signInCookieOf(resp)
	if state == "" || cookie == nil {
		t.Fatalf("%s: login sent %q and set %q", path, resp.Header.Get("Location"), resp.Header.Values("Set-Cookie"))
	}
	return state, cookie
}

func TestASignInCookieIsSetForTheCallbacksAlone(t *testing.T) {
	for _, basePath := range []string{"", "/base"} {
		app, _ := providerSignInApp(basePath)
		for _, path := range []string{"google", "github", "oauth2/gitlab"} {
			_, c := startSignInAt(t, app, basePath, path)
			if c.Value == "" || c.Path != basePath+"/api/v1/auth/" || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode ||
				c.Domain != ".example.com" || !c.Expires.After(time.Now().Add(5*time.Minute)) {
				t.Errorf("%s%s: sign-in cookie %+v", basePath, path, c)
			}
		}
	}
	// Each sign-in gets a nonce of its own.
	app, _ := providerSignInApp("")
	if _, a := startSignInAt(t, app, "", "google"); a.Value == func() string { _, b := startSignInAt(t, app, "", "google"); return b.Value }() {
		t.Error("two sign-ins got the same nonce")
	}
}

// Login CSRF: someone starts a sign-in with their own account and sends the
// callback to another person. Their browser holds no sign-in cookie, or one of
// a sign-in of its own, and is signed in as nobody.
func TestASignInFinishesOnlyInTheBrowserThatStartedIt(t *testing.T) {
	for _, path := range []string{"google", "github", "oauth2/gitlab"} {
		for name, cookie := range map[string]*http.Cookie{
			"no cookie":         nil,
			"an empty one":      {Name: _signInCookie, Value: ""},
			"its own sign-in's": {Name: _signInCookie, Value: "another-nonce"},
		} {
			app, ctrl := providerSignInApp("")
			state, _ := startSignInAt(t, app, "", path)
			req := httptest.NewRequest(http.MethodGet, "https://app.example.com/auth/"+path+"/callback?code=c&state="+url.QueryEscape(state), nil)
			if cookie != nil {
				req.AddCookie(cookie)
			}
			resp, err := app.Test(req)
			if err != nil {
				t.Fatal(err)
			}
			if ctrl.sawEmail != "" || sessionAt(resp) != nil {
				t.Errorf("%s with %s: signed in as %q", path, name, ctrl.sawEmail)
			}
			if path != "oauth2/gitlab" && resp.Header.Get("Location") != "/login?error=signInExpired" {
				t.Errorf("%s with %s: to %q", path, name, resp.Header.Get("Location"))
			}
			if path == "oauth2/gitlab" && resp.StatusCode != http.StatusBadRequest {
				t.Errorf("%s with %s: %d", path, name, resp.StatusCode)
			}
		}
	}
}

func TestASignInSpendsItsCookie(t *testing.T) {
	for _, path := range []string{"google", "github", "oauth2/gitlab"} {
		app, ctrl := providerSignInApp("/base")
		state, cookie := startSignInAt(t, app, "/base", path)
		callback := func() *http.Response {
			req := httptest.NewRequest(http.MethodGet, "https://app.example.com/auth/"+path+"/callback?code=c&state="+url.QueryEscape(state), nil)
			req.AddCookie(cookie)
			resp, err := app.Test(req)
			if err != nil {
				t.Fatal(err)
			}
			return resp
		}
		resp := callback()
		if ctrl.sawEmail != "a@b.com" || sessionAt(resp) == nil || resp.Header.Get("Location") != "/base/after" {
			t.Fatalf("%s: signed in as %q, to %q", path, ctrl.sawEmail, resp.Header.Get("Location"))
		}
		if c := signInCookieOf(resp); c == nil || c.Value != "" || !c.Expires.Before(time.Now()) || c.Path != "/base/api/v1/auth/" || c.Domain != ".example.com" {
			t.Errorf("%s: sign-in cookie left as %+v, want it expired", path, c)
		}
	}
}
