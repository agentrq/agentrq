// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/hosts"
)

// In the home region a sign-in finishes at the address it started at, the
// region's own or the one with no region, so its session is in the cookies
// that address's app sends. From BaseURL's own host, and any other, it is sent
// back to BaseURL.
func TestASignInFinishesWhereItStarted(t *testing.T) {
	home := hosts.Deployment{Domain: "example.com", BaseURL: "https://us.app.example.com/base", BasePath: "/base", Region: "us", Home: true}
	homeAtBare := hosts.Deployment{Domain: "example.com", BaseURL: "https://app.example.com/base", BasePath: "/base", Region: "us", Home: true}
	eu := hosts.Deployment{Domain: "example.com", BaseURL: "https://eu.app.example.com/base", BasePath: "/base", Region: "eu"}
	const path = "/base/api/v1/auth/acme/callback"
	for _, tc := range []struct {
		d    hosts.Deployment
		host string
		want string // the address the sign-in started at; "", BaseURL's
	}{
		{home, "app.example.com", "https://app.example.com"},
		{home, "us.app.example.com", ""},
		{home, "app.example.com:8443", ""},
		{home, "app.example.com.evil.test", ""},
		{home, "evil.test", ""},
		{home, "mcp.example.com", ""},
		{home, "eu.app.example.com", ""},
		{homeAtBare, "us.app.example.com", "https://us.app.example.com"},
		{homeAtBare, "app.example.com", ""},
		{eu, "eu.app.example.com", ""},
	} {
		want := tc.d.BaseURL + "/api/v1/auth/acme/callback"
		if tc.want != "" {
			want = tc.want + path
		}
		app := providerApp(&handler{
			tokenSvc: &authPathTokens{}, crud: &authPathCrud{}, basePath: "/base", baseURL: tc.d.BaseURL, regions: usAndEU,
			domain: "example.com", cookieSecure: true, deployment: tc.d,
		})
		get := func(target string) *http.Response {
			resp, err := app.Test(withSignInCookie(httptest.NewRequest(http.MethodGet, "http://"+tc.host+target, nil)))
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusFound {
				t.Errorf("%s at %s: %d, want 302", target, tc.host, resp.StatusCode)
			}
			return resp
		}
		if loc := get("/auth/acme/login").Header.Get("Location"); !strings.Contains(loc, "redirect_uri="+url.QueryEscape(want)+"&") {
			t.Errorf("%s (%s): sent to %q, want back to %q", tc.host, tc.d.Region, loc, want)
		}
		resp := get("/auth/acme/callback?code=c&state=" + url.QueryEscape(startedHere(acme)+":/base/x"))
		if loc := resp.Header.Get("Location"); loc != "/base/x" {
			t.Errorf("%s: Location = %q, want /base/x", tc.host, loc)
		}
		if c := sessionAt(resp); c == nil || c.Domain != "" {
			t.Errorf("%s: session cookie = %+v, want one at this host alone", tc.host, c)
		}
		// The admin's config page names each callback a provider is sent.
		if tc.want != "" && !slices.Contains(tc.d.SignInURLs(), tc.want+"/base") {
			t.Errorf("%s: callback %q is at none of %q", tc.host, want, tc.d.SignInURLs())
		}
	}
}

// sessionAt is the access cookie resp sets, not one it expires; nil for none.
func sessionAt(resp *http.Response) *http.Cookie {
	for _, c := range resp.Cookies() {
		if c.Name == _accessCookie && c.MaxAge >= 0 && c.Value != "" {
			return c
		}
	}
	return nil
}
