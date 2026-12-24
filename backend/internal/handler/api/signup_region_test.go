// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	regionctrl "github.com/agentrq/agentrq/backend/internal/controller/region"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/hosts"
	"github.com/gofiber/fiber/v3"
)

type fixedRegions struct {
	regionctrl.Controller
	regions entity.Regions
}

func (f fixedRegions) Regions() entity.Regions { return f.regions }

var usAndEU = fixedRegions{regions: entity.Regions{Current: "us", List: []entity.Region{{ID: "us", Name: "United States"}, {ID: "eu", Name: "Europe"}}}}

// regionApp is the sign-in routes of the us region, whose crud answers every
// sign-in with crudErr.
func regionApp(basePath string, regions regionctrl.Controller, crudErr error) (*fiber.App, *authPathCrud) {
	ctrl := &authPathCrud{err: crudErr}
	provider := &mockAuthService{exchangeFunc: func(context.Context, string) (*auth.User, error) {
		return &auth.User{Sub: "s1", Email: "a@b.com", Name: "Ada"}, nil
	}}
	own := "us"
	if regions == nil {
		own = ""
	}
	return authPathApp(&handler{
		tokenSvc: &authPathTokens{}, crud: ctrl, basePath: basePath, regions: regions,
		auth: provider, googleClientID: "id", githubAuth: provider, githubClientID: "id",
		oauth2Logins:     []OAuth2Login{{ID: "gitlab", Name: "GitLab", Service: provider}},
		rootLoginEnabled: true, rootToken: "s3cret",
		domain: "example.com", cookieSecure: true,
		deployment: hosts.Deployment{Domain: "example.com", BaseURL: "https://us.app.example.com" + basePath, Region: own},
	}), ctrl
}

func regionGet(t *testing.T, app *fiber.App, method, path, body string) *http.Response {
	t.Helper()
	rq := withSignInCookie(httptest.NewRequest(method, "http://us.app.example.com"+path, strings.NewReader(body)))
	rq.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(rq)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

// regionHint is the hint cookie resp sets, or nil.
func regionHint(resp *http.Response) *http.Cookie {
	for _, c := range resp.Cookies() {
		if c.Name == "agentrq_region" {
			return c
		}
	}
	return nil
}

// providers are each sign-in route's path and the name its state carries.
var providers = map[string]string{"google": "google", "github": "github", "oauth2/gitlab": "oauth2:gitlab"}

func TestAProviderSignInCarriesTheChosenRegion(t *testing.T) {
	for path, name := range providers {
		for query, tc := range map[string]struct {
			regions regionctrl.Controller
			state   string
			hint    bool
		}{
			"?region=us&redirect_url=/a": {usAndEU, "signUp:us:" + name + ":/a", true},
			// Another region's account is made by that region's server alone.
			"?region=eu&redirect_url=/a": {usAndEU, name + ":/a", false},
			"?redirect_url=/a":           {usAndEU, name + ":/a", false},
			"?region=us&redirect_url=/b": {nil, name + ":/b", false},
		} {
			app, _ := regionApp("", tc.regions, nil)
			resp := regionGet(t, app, http.MethodGet, "/auth/"+path+"/login"+query, "")
			if got, want := unboundState(t, resp), tc.state; got != want {
				t.Errorf("%s%s: Location = %q, want %q", path, query, got, want)
			}
			if got := regionHint(resp); (got != nil) != tc.hint {
				t.Errorf("%s%s: hint cookie = %v", path, query, got)
			}
		}
	}
}

func TestACallbackSignsUpOnlyWhereTheStateSays(t *testing.T) {
	for path, name := range providers {
		for state, want := range map[string]string{
			startedHere("signUp:us:"+name) + ":/a": "us",
			startedHere(name) + ":/a":              "",
			startedHere("signUp:eu:"+name) + ":/a": "",
		} {
			app, ctrl := regionApp("", usAndEU, nil)
			resp := regionGet(t, app, http.MethodGet, "/auth/"+path+"/callback?code=c&state="+url.QueryEscape(state), "")
			if ctrl.sawSignUpRegion != want {
				t.Errorf("%s, state %q: sign-up region %q, want %q", path, state, ctrl.sawSignUpRegion, want)
			}
			if strings.HasPrefix(state, "signUp:eu") {
				continue // no state of this server's: where it lands is not at issue
			}
			if loc := resp.Header.Get("Location"); loc != "/a" {
				t.Errorf("%s, state %q: Location = %q, want /a", path, state, loc)
			}
		}
	}
}

func TestASignInWithNoAccountInTheRegionGoesBackToTheLoginPage(t *testing.T) {
	for path, name := range providers {
		for state, want := range map[string]string{
			startedHere(name) + ":/base/":                  "/base/login?error=noAccountInRegion",
			startedHere(name) + ":/base/invite?x=1&y=2":    "/base/login?error=noAccountInRegion&redirect_url=%2Fbase%2Finvite%3Fx%3D1%26y%3D2",
			startedHere(name) + ":https://evil.example/go": "/base/login?error=noAccountInRegion",
		} {
			app, _ := regionApp("/base", usAndEU, entity.ErrNoAccountInRegion)
			resp := regionGet(t, app, http.MethodGet, "/auth/"+path+"/callback?code=c&state="+url.QueryEscape(state), "")
			if got := resp.Header.Get("Location"); resp.StatusCode != http.StatusFound || got != want {
				t.Errorf("%s, state %q: %d to %q, want 302 to %q", path, state, resp.StatusCode, got, want)
			}
			if cookies := setCookies(resp); strings.Contains(cookies, "at=") || regionHint(resp) != nil {
				t.Errorf("%s: Set-Cookie = %s, want no session and no hint", path, cookies)
			}
		}
	}
}

// With the state expired nobody knows whether it was a sign-up, so the page
// does not claim there is no account.
func TestASignUpThatTookTooLongIsToldSo(t *testing.T) {
	for _, path := range []string{"google", "github"} {
		app, _ := regionApp("", usAndEU, entity.ErrNoAccountInRegion)
		resp := regionGet(t, app, http.MethodGet, "/auth/"+path+"/callback?code=c&state=old", "")
		if got := resp.Header.Get("Location"); got != "/login?error=signInExpired" {
			t.Errorf("%s: Location = %q", path, got)
		}
	}
}

func TestASignInRemembersTheRegion(t *testing.T) {
	app, ctrl := regionApp("", usAndEU, nil)
	got := regionHint(regionGet(t, app, http.MethodPost, "/auth/root/login", `{"rootToken":"s3cret"}`))
	if got == nil || got.Value != "us" || strings.TrimPrefix(got.Domain, ".") != "example.com" || got.Path != "/" || !got.Secure || got.HttpOnly || got.SameSite != http.SameSiteLaxMode {
		t.Fatalf("hint cookie = %+v", got)
	}
	if !ctrl.sawRoot {
		t.Error("root signed in as anyone else would")
	}

	app, _ = regionApp("", nil, nil)
	if got := regionHint(regionGet(t, app, http.MethodPost, "/auth/root/login", `{"rootToken":"s3cret"}`)); got != nil {
		t.Errorf("without regions: hint cookie = %+v", got)
	}
}

// The user names the region the account is in and the app's own origins; with
// no regions, only the origins.
func TestAuthenticatedUserNamesItsRegionAndOrigins(t *testing.T) {
	home := hosts.Deployment{Domain: "example.com", BaseURL: "https://us.app.example.com", Region: "us", Home: true}
	for _, tc := range []struct {
		name    string
		regions regionctrl.Controller
		d       hosts.Deployment
		want    []string
		absent  string
	}{
		{"home region", usAndEU, home, []string{
			`"appOrigins":["https://us.app.example.com","https://app.example.com"]`,
			`"region":{"id":"us","name":"United States","appUrl":"https://us.app.example.com"}`,
		}, ""},
		// A machine enrolled at the host with no region would follow it to
		// whichever region is home later.
		{"home region at the host with no region", usAndEU, hosts.Deployment{Domain: "example.com", BaseURL: "https://app.example.com", Region: "us", Home: true}, []string{
			`"appOrigins":["https://app.example.com","https://us.app.example.com"]`,
			`"region":{"id":"us","name":"United States","appUrl":"https://us.app.example.com"}`,
		}, ""},
		{"a region not listed first", fixedRegions{regions: entity.Regions{Current: "eu", List: usAndEU.regions.List}}, hosts.Deployment{Domain: "example.com", BaseURL: "https://eu.app.example.com", Region: "eu"}, []string{
			`"appOrigins":["https://eu.app.example.com"]`,
			`"region":{"id":"eu","name":"Europe","appUrl":"https://eu.app.example.com"}`,
		}, ""},
		{"a region before its list is saved", fixedRegions{regions: entity.Regions{Current: "us"}}, home, []string{`"appOrigins":["https://us.app.example.com","https://app.example.com"]`}, `"region"`},
		{"no regions", nil, hosts.Deployment{BaseURL: "http://localhost:3000"}, []string{`"appOrigins":["http://localhost:3000"]`}, `"region"`},
		{"no origins", nil, hosts.Deployment{}, []string{`"appOrigins":[]`, `"deletedAccountRetentionDays":90`}, `"region"`},
	} {
		h := &handler{regions: tc.regions, deployment: tc.d, deletedRetention: 90 * 24 * time.Hour}
		app := fiber.New()
		app.Get("/auth/user", func(c fiber.Ctx) error {
			c.Locals("user_id", "u1")
			return h.getAuthenticatedUser()(c)
		})
		res, err := app.Test(httptest.NewRequest(http.MethodGet, "/auth/user", nil))
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		for _, w := range tc.want {
			if !strings.Contains(string(body), w) {
				t.Errorf("%s: %s lacks %s", tc.name, body, w)
			}
		}
		if tc.absent != "" && strings.Contains(string(body), tc.absent) {
			t.Errorf("%s: %s has %s", tc.name, body, tc.absent)
		}
	}
}
