// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func validProvider() OAuth2Provider {
	return OAuth2Provider{
		ID: "gitlab", ClientID: "cid", ClientSecret: "sec",
		AuthURL: "https://gitlab.example/oauth/authorize", TokenURL: "https://gitlab.example/oauth/token",
		UserInfoURL: "https://gitlab.example/oauth/userinfo", Scopes: []string{"openid", "email"},
	}
}

// userInfoServer is a provider's token and userinfo endpoints on the
// loopback interface.
func userInfoServer(t *testing.T, status int, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			if err := r.ParseForm(); err != nil || r.Form.Get("code") != "c1" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"tok","token_type":"Bearer"}`))
		case "/userinfo":
			if r.Header.Get("Authorization") != "Bearer tok" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func providerAt(srv *httptest.Server) Service {
	p := validProvider()
	p.AuthURL, p.TokenURL, p.UserInfoURL = srv.URL+"/authorize", srv.URL+"/token", srv.URL+"/userinfo"
	return NewOAuth2(p, "https://app.example/api/v1/auth/oauth2/gitlab/callback")
}

func TestOAuth2AuthURL(t *testing.T) {
	got, err := url.Parse(NewOAuth2(validProvider(), "https://app.example/cb").GetAuthURL("st", ""))
	if err != nil {
		t.Fatal(err)
	}
	q := got.Query()
	if got.Host != "gitlab.example" || got.Path != "/oauth/authorize" || q.Get("state") != "st" || q.Get("client_id") != "cid" ||
		q.Get("redirect_uri") != "https://app.example/cb" || q.Get("scope") != "openid email" || q.Get("response_type") != "code" {
		t.Errorf("auth URL = %s", got)
	}
	if got, _ := url.Parse(NewOAuth2(validProvider(), "https://app.example/cb").GetAuthURL("st", "https://us.app.example/cb")); got.Query().Get("redirect_uri") != "https://us.app.example/cb" {
		t.Errorf("auth URL sent elsewhere = %s", got)
	}
}

func TestOAuth2Exchange(t *testing.T) {
	ctx := context.Background()

	t.Run("reads the verified address", func(t *testing.T) {
		for _, verified := range []string{`true`, `"true"`} {
			srv := userInfoServer(t, http.StatusOK, `{"sub":"42","email":"a@b.com","email_verified":`+verified+`}`)
			u, err := providerAt(srv).Exchange(ctx, "c1", "")
			if err != nil {
				t.Fatal(err)
			}
			if *u != (User{Email: "a@b.com"}) {
				t.Errorf("user = %+v", *u)
			}
		}
	})

	t.Run("refuses an email the provider has not verified", func(t *testing.T) {
		for _, body := range []string{
			`{"sub":"1","email":"a@b.com","email_verified":false}`,
			`{"sub":"1","email":"a@b.com","email_verified":"false"}`,
			`{"sub":"1","email":"a@b.com"}`,
			`{"sub":"1","email_verified":true}`,
		} {
			srv := userInfoServer(t, http.StatusOK, body)
			if _, err := providerAt(srv).Exchange(ctx, "c1", ""); !errors.Is(err, ErrEmailNotVerified) {
				t.Errorf("%s: err = %v, want ErrEmailNotVerified", body, err)
			}
		}
	})

	t.Run("fails on a refused code, a failing or garbled userinfo", func(t *testing.T) {
		srv := userInfoServer(t, http.StatusOK, `{}`)
		if _, err := providerAt(srv).Exchange(ctx, "bad", ""); err == nil || !strings.Contains(err.Error(), "gitlab oauth exchange") {
			t.Errorf("refused code: err = %v", err)
		}
		srv = userInfoServer(t, http.StatusInternalServerError, `{}`)
		if _, err := providerAt(srv).Exchange(ctx, "c1", ""); err == nil || !strings.Contains(err.Error(), "userinfo status: 500") {
			t.Errorf("failing userinfo: err = %v", err)
		}
		srv = userInfoServer(t, http.StatusOK, `not json`)
		if _, err := providerAt(srv).Exchange(ctx, "c1", ""); err == nil || !strings.Contains(err.Error(), "decode userinfo") {
			t.Errorf("garbled userinfo: err = %v", err)
		}
	})

	t.Run("fails when userinfo cannot be reached", func(t *testing.T) {
		srv := userInfoServer(t, http.StatusOK, `{}`)
		p := validProvider()
		p.TokenURL, p.UserInfoURL = srv.URL+"/token", "http://127.0.0.1:1/userinfo"
		if _, err := NewOAuth2(p, "https://app.example/cb").Exchange(ctx, "c1", ""); err == nil || !strings.Contains(err.Error(), "get userinfo") {
			t.Errorf("err = %v", err)
		}
	})
}
