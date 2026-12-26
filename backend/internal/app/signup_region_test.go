// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/region"
)

// The whole server in eu: a provider sign-in by someone with no account makes
// none, and a sign-up that chose eu does.
func TestAServerInARegionMakesAnAccountOnlyForASignUp(t *testing.T) {
	p := &provider{email: "new@example.com"}
	withAddOns(t, p.addOn())
	a := newTestApp(t, p.configure, func(cfg *Config) {
		cfg.App.Domain, cfg.App.BaseURL, cfg.App.CookieSecure, cfg.Regions = "example.com", defaultBaseURL, "true", regionConfig("eu", false)
	}, keepingAccounts(t))
	get := func(target string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "https://eu.app.example.com"+target, nil)
		for _, c := range cookies {
			req.AddCookie(c)
		}
		a.server.(http.Handler).ServeHTTP(rec, req)
		return rec
	}
	signIn := func(query string) *httptest.ResponseRecorder {
		login := get("/api/v1/auth/acme/login" + query)
		to, err := url.Parse(login.Header().Get("Location"))
		if err != nil || to.Query().Get("state") == "" {
			t.Fatalf("login went to %v", to)
		}
		return get("/api/v1/auth/acme/callback?state="+url.QueryEscape(to.Query().Get("state")), login.Result().Cookies()...)
	}

	rec := signIn("")
	if loc := rec.Header().Get("Location"); loc != "/login?error=noAccountInRegion" || strings.Contains(rec.Header().Get("Set-Cookie"), "at=") {
		t.Fatalf("a sign-in with no account: %d to %q, cookies %q", rec.Code, loc, rec.Header().Get("Set-Cookie"))
	}
	if rec := signIn("?region=us"); rec.Header().Get("Location") != "/login?error=noAccountInRegion" {
		t.Fatalf("a sign-up for another region: to %q", rec.Header().Get("Location"))
	}
	rec = signIn("?region=eu")
	if loc := rec.Header().Get("Location"); loc != "/" || !strings.Contains(strings.Join(rec.Header().Values("Set-Cookie"), "\n"), "at=") {
		t.Fatalf("a sign-up here: %d to %q, cookies %q", rec.Code, loc, rec.Header().Values("Set-Cookie"))
	}
	// Signed up, the plain sign-in finds the account.
	if loc := signIn("").Header().Get("Location"); loc != "/" {
		t.Fatalf("signing in again: to %q", loc)
	}
}

// A server given its region before the list is saved: the sign-up page offers
// no region yet, so a provider sign-in makes the account rather than refuse
// everyone.
func TestARegionWithNoListYetMakesAnAccountAtSignIn(t *testing.T) {
	p := &provider{email: "first@example.com"}
	withAddOns(t, p.addOn())
	a := newTestApp(t, p.configure, func(cfg *Config) {
		cfg.App.Domain, cfg.App.BaseURL, cfg.App.CookieSecure, cfg.Regions = "example.com", defaultBaseURL, "true", region.Config{Current: "us"}
	}, keepingAccounts(t))
	get := func(target string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "https://us.app.example.com"+target, nil)
		for _, c := range cookies {
			req.AddCookie(c)
		}
		a.server.(http.Handler).ServeHTTP(rec, req)
		return rec
	}
	login := get("/api/v1/auth/acme/login")
	to, err := url.Parse(login.Header().Get("Location"))
	if err != nil || to.Query().Get("state") == "" {
		t.Fatalf("login went to %v", to)
	}
	callback := "/api/v1/auth/acme/callback?state=" + url.QueryEscape(to.Query().Get("state"))
	// Sent to another browser, the callback signs nobody in.
	if rec := get(callback); rec.Header().Get("Location") != "/login?error=signInExpired" || strings.Contains(strings.Join(rec.Header().Values("Set-Cookie"), "\n"), "at=") {
		t.Fatalf("a callback in another browser: %d, cookies %q", rec.Code, rec.Header().Values("Set-Cookie"))
	}
	rec := get(callback, login.Result().Cookies()...)
	if loc := rec.Header().Get("Location"); loc != "/" || !strings.Contains(strings.Join(rec.Header().Values("Set-Cookie"), "\n"), "at=") {
		t.Fatalf("a first sign-in: %d to %q, cookies %q", rec.Code, loc, rec.Header().Values("Set-Cookie"))
	}
}
