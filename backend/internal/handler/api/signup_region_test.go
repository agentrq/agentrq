// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	regionctrl "github.com/agentrq/agentrq/backend/internal/controller/region"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/hosts"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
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
	own := "us"
	if regions == nil {
		own = ""
	}
	return providerApp(&handler{
		tokenSvc: &authPathTokens{}, crud: ctrl, basePath: basePath, regions: regions,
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

func TestAProviderSignInCarriesTheChosenRegion(t *testing.T) {
	for query, tc := range map[string]struct {
		regions regionctrl.Controller
		state   string
		hint    bool
	}{
		"?region=us&redirect_url=/a": {usAndEU, "signUp:us:" + acme + ":/a", true},
		// Another region's account is made by that region's server alone.
		"?region=eu&redirect_url=/a": {usAndEU, acme + ":/a", false},
		"?redirect_url=/a":           {usAndEU, acme + ":/a", false},
		"?region=us&redirect_url=/b": {nil, acme + ":/b", false},
	} {
		app, _ := regionApp("", tc.regions, nil)
		resp := regionGet(t, app, http.MethodGet, "/auth/acme/login"+query, "")
		if got, want := unboundState(t, resp), tc.state; got != want {
			t.Errorf("%s: state = %q, want %q", query, got, want)
		}
		if got := regionHint(resp); (got != nil) != tc.hint {
			t.Errorf("%s: hint cookie = %v", query, got)
		}
	}
}

func TestACallbackSignsUpOnlyWhereTheStateSays(t *testing.T) {
	for state, want := range map[string]string{
		startedHere("signUp:us:"+acme) + ":/a": "us",
		startedHere(acme) + ":/a":              "",
		startedHere("signUp:eu:"+acme) + ":/a": "",
	} {
		app, ctrl := regionApp("", usAndEU, nil)
		resp := regionGet(t, app, http.MethodGet, "/auth/acme/callback?code=c&state="+url.QueryEscape(state), "")
		if ctrl.sawSignUpRegion != want {
			t.Errorf("state %q: sign-up region %q, want %q", state, ctrl.sawSignUpRegion, want)
		}
		if strings.HasPrefix(state, "signUp:eu") {
			continue // no state of this server's: where it lands is not at issue
		}
		if loc := resp.Header.Get("Location"); loc != "/a" {
			t.Errorf("state %q: Location = %q, want /a", state, loc)
		}
	}
}

func TestASignInWithNoAccountInTheRegionGoesBackToTheLoginPage(t *testing.T) {
	for state, want := range map[string]string{
		startedHere(acme) + ":/base/":                  "/base/login?error=noAccountInRegion",
		startedHere(acme) + ":/base/invite?x=1&y=2":    "/base/login?error=noAccountInRegion&redirect_url=%2Fbase%2Finvite%3Fx%3D1%26y%3D2",
		startedHere(acme) + ":https://evil.example/go": "/base/login?error=noAccountInRegion",
	} {
		app, _ := regionApp("/base", usAndEU, entity.ErrNoAccountInRegion)
		resp := regionGet(t, app, http.MethodGet, "/auth/acme/callback?code=c&state="+url.QueryEscape(state), "")
		if got := resp.Header.Get("Location"); resp.StatusCode != http.StatusFound || got != want {
			t.Errorf("state %q: %d to %q, want 302 to %q", state, resp.StatusCode, got, want)
		}
		if cookies := setCookies(resp); strings.Contains(cookies, "at=") || regionHint(resp) != nil {
			t.Errorf("Set-Cookie = %s, want no session and no hint", cookies)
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
		{"no regions", nil, hosts.Deployment{BaseURL: "http://localhost:3000"}, []string{`"appOrigins":["http://localhost:3000"]`, `"exportsOff":[]`, `"attachmentLimits":{"fileBytes":4194304,"requestBytes":6640984}`}, `"region"`},
		{"no origins", nil, hosts.Deployment{}, []string{`"appOrigins":[]`}, `"region"`},
	} {
		h := &handler{regions: tc.regions, deployment: tc.d}
		app := fiber.New()
		app.Get("/auth/user", func(c fiber.Ctx) error {
			signedin.Set(c, "u1", "u1")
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
