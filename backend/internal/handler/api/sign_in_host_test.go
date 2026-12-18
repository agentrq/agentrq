// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/hosts"
)

// In the home region a sign-in finishes at the address it started at, the
// region's own or the one with no region, so its session is in the cookies
// that address's app sends. BaseURL's own host, and any other, give the
// provider no callback: it keeps the one the server was made with.
func TestASignInFinishesWhereItStarted(t *testing.T) {
	home := hosts.Deployment{Domain: "example.com", BaseURL: "https://us.app.example.com/base", BasePath: "/base", Region: "us", Home: true}
	homeAtBare := hosts.Deployment{Domain: "example.com", BaseURL: "https://app.example.com/base", BasePath: "/base", Region: "us", Home: true}
	eu := hosts.Deployment{Domain: "example.com", BaseURL: "https://eu.app.example.com/base", BasePath: "/base", Region: "eu"}
	for path, name := range providers {
		for _, tc := range []struct {
			d    hosts.Deployment
			host string
			want string
		}{
			{home, "app.example.com", "https://app.example.com/base/api/v1/auth/" + path + "/callback"},
			{home, "us.app.example.com", ""},
			{home, "app.example.com:8443", ""},
			{home, "app.example.com.evil.test", ""},
			{home, "evil.test", ""},
			{home, "mcp.example.com", ""},
			{home, "eu.app.example.com", ""},
			{homeAtBare, "us.app.example.com", "https://us.app.example.com/base/api/v1/auth/" + path + "/callback"},
			{homeAtBare, "app.example.com", ""},
			{eu, "eu.app.example.com", ""},
		} {
			provider := &mockAuthService{exchangeFunc: func(context.Context, string) (*auth.User, error) {
				return &auth.User{Sub: "s1", Email: "a@b.com", Name: "Ada"}, nil
			}}
			app := authPathApp(&handler{
				tokenSvc: &authPathTokens{}, crud: &authPathCrud{}, basePath: "/base", regions: usAndEU,
				auth: provider, googleClientID: "id", githubAuth: provider, githubClientID: "id",
				oauth2Logins: []OAuth2Login{{ID: "gitlab", Name: "GitLab", Service: provider}},
				domain:       "example.com", cookieSecure: true, deployment: tc.d,
			})
			for _, target := range []string{"/auth/" + path + "/login", "/auth/" + path + "/callback?code=c&state=" + url.QueryEscape(startedHere(name)+":/base/x")} {
				resp, err := app.Test(withSignInCookie(httptest.NewRequest(http.MethodGet, "http://"+tc.host+target, nil)))
				if err != nil {
					t.Fatal(err)
				}
				_ = resp.Body.Close()
				if resp.StatusCode != http.StatusFound {
					t.Errorf("%s at %s: %d, want 302", target, tc.host, resp.StatusCode)
				}
				if strings.Contains(target, "callback") {
					if loc := resp.Header.Get("Location"); loc != "/base/x" {
						t.Errorf("%s at %s: Location = %q, want /base/x", path, tc.host, loc)
					}
					if c := sessionAt(resp); c == nil || c.Domain != "" {
						t.Errorf("%s at %s: session cookie = %+v, want one at this host alone", path, tc.host, c)
					}
				}
			}
			// The admin's Auth tab names each callback a provider is sent.
			if tc.want != "" && !slices.Contains(tc.d.SignInURLs(), strings.TrimSuffix(tc.want, "/api/v1/auth/"+path+"/callback")) {
				t.Errorf("%s at %s: callback %q is at none of %q", path, tc.host, tc.want, tc.d.SignInURLs())
			}
			if len(provider.callbacks) != 2 || provider.callbacks[0] != tc.want || provider.callbacks[1] != tc.want {
				t.Errorf("%s at %s (%s): callbacks %q, want %q at both ends", path, tc.host, tc.d.Region, provider.callbacks, tc.want)
			}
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
