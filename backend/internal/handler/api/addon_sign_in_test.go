// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/hosts"
)

// foundCrud is authPathCrud whose account, or the lack of one, is given.
type foundCrud struct {
	authPathCrud
	account entity.User
	findErr error
}

func (m *foundCrud) FindUserByID(context.Context, int64) (entity.User, error) {
	return m.account, m.findErr
}

// during runs f in a request to a handler, and answers with its response.
func during(t *testing.T, req *http.Request, f func(c fiber.Ctx) error) *http.Response {
	t.Helper()
	app := fiber.New()
	app.All("/*", f)
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestAddOnAccount(t *testing.T) {
	down := errors.New("database is down")
	for name, tc := range map[string]struct {
		email   string
		crudErr error
		want    error
	}{
		"an account":        {"a@b.com", nil, nil},
		"no email":          {" ", nil, errNoEmail},
		"root":              {"a@b.com", entity.ErrRootAccountEmail, addon.ErrRootAccount},
		"another region":    {"a@b.com", entity.ErrNoAccountInRegion, addon.ErrNoAccountInRegion},
		"the license limit": {"a@b.com", entity.ErrLicenseUserLimit, addon.ErrLicenseUserLimit},
		"sign-ups off":      {"a@b.com", entity.ErrSignUpsOff, addon.ErrSignUpsOff},
		"no database":       {"a@b.com", down, down},
	} {
		ctrl := &authPathCrud{err: tc.crudErr}
		user, err := (&handler{crud: ctrl}).SignIn().Account(context.Background(), addon.Person{Email: tc.email, SignUpRegion: "us"})
		if !errors.Is(err, tc.want) || (err == nil) != (user.ID == 7) {
			t.Errorf("%s: %+v, %v", name, user, err)
		}
		if err == nil && (ctrl.sawSignUpRegion != "us" || ctrl.sawRoot) {
			t.Errorf("%s: asked for region %q, root %v", name, ctrl.sawSignUpRegion, ctrl.sawRoot)
		}
	}
}

// A session is the server's to start: for an account there is, never root's,
// with its cookies, audit line and count as any other sign-in.
func TestAddOnStart(t *testing.T) {
	ada := entity.User{ID: 7, Email: "a@b.com"}
	down := errors.New("database is down")
	for name, tc := range map[string]struct {
		account entity.User
		findErr error
		email   string
		signErr error
		want    error
	}{
		"an account":         {account: ada, email: "a@b.com"},
		"root's account":     {account: entity.User{ID: 1, Email: rootaccount.Email}, email: "a@b.com", want: addon.ErrRootAccount},
		"root's address":     {account: ada, email: "Root@agentrq.local", want: addon.ErrRootAccount},
		"no such account":    {findErr: entity.ErrNotFound, want: addon.ErrNotFound},
		"no database":        {findErr: down, want: down},
		"a token not signed": {account: ada, email: "a@b.com", signErr: down, want: down},
	} {
		t.Run(name, func(t *testing.T) {
			trail := captureAudit(t)
			ctrl := &foundCrud{account: tc.account, findErr: tc.findErr}
			h := &handler{crud: ctrl, tokenSvc: &authPathTokens{tokenErr: tc.signErr}}
			var got error
			resp := during(t, httptest.NewRequest(http.MethodGet, "/", nil), func(c fiber.Ctx) error {
				got = h.SignIn().Start(c, addon.NewSession{User: addon.User{ID: 7, Email: tc.email}, Method: "oidc", Provider: "acme"})
				return nil
			})
			if !errors.Is(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			if tc.want != nil {
				if sessionAt(resp) != nil || len(ctrl.signIns) != 0 {
					t.Errorf("a refused session was started: %q, %v", setCookies(resp), ctrl.signIns)
				}
				return
			}
			if sessionAt(resp) == nil || len(ctrl.signIns) != 1 || ctrl.signIns[0].UserID != 7 {
				t.Errorf("cookies %q, counted %+v", setCookies(resp), ctrl.signIns)
			}
			trail.one(map[string]any{"action": "auth.login", "outcome": "success", "method": "oidc", "provider": "acme", "user_id": "00000000007"})
		})
	}
}

// An add-on's callback is at the host the person came to, or else at the app's
// address.
func TestAddOnCallbackURL(t *testing.T) {
	h := &handler{
		baseURL: "https://us.app.example.com/base", regions: usAndEU, domain: "example.com",
		deployment: hosts.Deployment{Domain: "example.com", BaseURL: "https://us.app.example.com/base", BasePath: "/base", Region: "us", Home: true},
	}
	for host, want := range map[string]string{
		"app.example.com":    "https://app.example.com/base/api/v1/auth/acme/callback",
		"us.app.example.com": "https://us.app.example.com/base/api/v1/auth/acme/callback",
		"evil.test":          "https://us.app.example.com/base/api/v1/auth/acme/callback",
	} {
		during(t, httptest.NewRequest(http.MethodGet, "http://"+host+"/", nil), func(c fiber.Ctx) error {
			if got := h.SignIn().CallbackURL(c, "/acme/callback"); got != want {
				t.Errorf("at %s: %q, want %q", host, got, want)
			}
			return nil
		})
	}
}

// Where a person goes after signing in is checked at both ends, and a state
// the server made for another use is no add-on's.
func TestAddOnStateIsItsOwn(t *testing.T) {
	tokens := auth.NewTokenService(auth.TokenConfig{APISecret: "a", MCPSecret: "m"})
	h := &handler{tokenSvc: tokens, basePath: "/base", regions: usAndEU}
	in := h.SignIn()
	finish := func(state string) (started addon.StartedSignIn, err error) {
		during(t, withSignInCookie(httptest.NewRequest(http.MethodGet, "/?state="+state, nil)), func(c fiber.Ctx) error {
			started, err = in.Finish(c, "google")
			return nil
		})
		return started, err
	}
	// The last reads in a browser as another site.
	for to, want := range map[string]string{"/base/x": "/base/x", "https://evil.test/": "/base/", "/\t/evil.com": "/base/"} {
		state, _ := tokens.CreateOAuthStateToken(to, startedHere("addon:google"))
		if started, err := finish(state); err != nil || started.RedirectURL != want {
			t.Errorf("going to %s: %+v, %v", to, started, err)
		}
	}
	own, _ := tokens.CreateOAuthStateToken("/base/x", startedHere("google"))
	for name, state := range map[string]string{"another use's state": own, "no state": "", "a forged one": "forged-not-a-jwt"} {
		if started, err := finish(state); err != addon.ErrSignInExpired {
			t.Errorf("%s: %+v, %v", name, started, err)
		}
	}
	if got := in.RedirectURL("https://evil.test/"); got != "/base/" {
		t.Errorf("RedirectURL let %q through", got)
	}
}

// Root signs in on the login page too, so an add-on that hangs or panics takes
// only its own providers off it.
func TestTheLoginPageOutlastsTheAddOn(t *testing.T) {
	stuck := make(chan struct{})
	defer close(stuck)
	for name, tc := range map[string]struct {
		page   func(context.Context) addon.LoginPage
		google bool
	}{
		"answers": {func(context.Context) addon.LoginPage { return addon.LoginPage{Google: true} }, true},
		"hangs":   {func(context.Context) addon.LoginPage { <-stuck; return addon.LoginPage{Google: true} }, false},
		"panics":  {func(context.Context) addon.LoginPage { panic("no config") }, false},
	} {
		h := &handler{rootLoginEnabled: true, rootToken: "s3cret", loginPageWait: 100 * time.Millisecond, addOnAuthn: &addon.Authn{LoginPage: tc.page}}
		resp := during(t, httptest.NewRequest(http.MethodGet, "/", nil), h.authConfig())
		var got struct {
			Root   bool `json:"rootLoginEnabled"`
			Google bool `json:"googleLoginEnabled"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&got); err != nil || resp.StatusCode != http.StatusOK || !got.Root || got.Google != tc.google {
			t.Errorf("%s: %d %+v %v", name, resp.StatusCode, got, err)
		}
	}
}

// The login page lists the add-on's providers besides Google and GitHub: never
// null, and never anything but what a button needs.
func TestAuthConfigListsTheAddOnsProviders(t *testing.T) {
	get := func(h *handler) string {
		resp := during(t, httptest.NewRequest(http.MethodGet, "/", nil), h.authConfig())
		var body struct {
			Google    bool            `json:"googleLoginEnabled"`
			GitHub    bool            `json:"githubLoginEnabled"`
			Providers json.RawMessage `json:"oauth2Providers"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf("%v %v %s", body.Google, body.GitHub, body.Providers)
	}
	if got := get(&handler{}); got != "false false []" {
		t.Errorf("without an add-on: %s", got)
	}
	h := &handler{addOnAuthn: &addon.Authn{LoginPage: func(context.Context) addon.LoginPage {
		return addon.LoginPage{GitHub: true, Providers: []addon.LoginProvider{{ID: "gitlab", Name: "GitLab", IconURL: "https://x/i"}}}
	}}}
	if got, want := get(h), `false true [{"id":"gitlab","name":"GitLab","iconUrl":"https://x/i"}]`; got != want {
		t.Errorf("with one: %s, want %s", got, want)
	}
}

// The login page is told only that there is no sign-in with a provider.
func TestAuthConfigSaysThereIsNoProviderSignIn(t *testing.T) {
	for _, want := range []bool{false, true} {
		h := &handler{noProviders: want}
		resp := during(t, httptest.NewRequest(http.MethodGet, "/", nil), h.authConfig())
		var body map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil || body["providerSignInUnavailable"] != want {
			t.Errorf("%v: %v %v", want, body["providerSignInUnavailable"], err)
		}
	}
}
