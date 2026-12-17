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

	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

// The whole server in eu: a provider sign-in by someone with no account makes
// none, and a sign-up that chose eu does.
func TestAServerInARegionMakesAnAccountOnlyForASignUp(t *testing.T) {
	idp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/token" {
			_, _ = w.Write([]byte(`{"access_token":"t","token_type":"bearer"}`))
			return
		}
		_, _ = w.Write([]byte(`{"sub":"s","email":"new@example.com","email_verified":true,"name":"New"}`))
	}))
	t.Cleanup(idp.Close)
	a := newTestApp(t, func(cfg *Config) {
		cfg.App.Domain, cfg.App.BaseURL, cfg.App.CookieSecure, cfg.Regions = "example.com", defaultBaseURL, "true", regionConfig("eu", false)
		cfg.Auth.OAuth2Providers = []auth.OAuth2Provider{{ID: "acme", Name: "Acme", ClientID: "c", ClientSecret: "s",
			AuthURL: idp.URL + "/authorize", TokenURL: idp.URL + "/token", UserInfoURL: idp.URL + "/userinfo"}}
	})
	get := func(target string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		a.server.(http.Handler).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "https://eu.app.example.com"+target, nil))
		return rec
	}
	signIn := func(query string) *httptest.ResponseRecorder {
		to, err := url.Parse(get("/api/v1/auth/oauth2/acme/login" + query).Header().Get("Location"))
		if err != nil || to.Query().Get("state") == "" {
			t.Fatalf("login went to %v", to)
		}
		return get("/api/v1/auth/oauth2/acme/callback?code=c&state=" + url.QueryEscape(to.Query().Get("state")))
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
