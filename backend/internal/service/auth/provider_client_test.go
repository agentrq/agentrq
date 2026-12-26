// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"golang.org/x/oauth2"
)

// redirectingProvider is an https provider whose path `moved` answers with a
// redirect to `to`.
func redirectingProvider(t *testing.T, moved, to string, status int) (*httptest.Server, context.Context) {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == moved:
			http.Redirect(w, r, to, status)
		case r.URL.Path == "/token":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"t0ken","token_type":"Bearer"}`))
		default:
			_, _ = w.Write([]byte(`{"sub":"1","email":"a@b.c","email_verified":true}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv, context.WithValue(context.Background(), oauth2.HTTPClient, srv.Client())
}

func signInAt(ctx context.Context, base string) error {
	_, err := NewOAuth2(OAuth2Provider{
		ID: "p", ClientID: "id", ClientSecret: "s3cret",
		AuthURL: base + "/authorize", TokenURL: base + "/token", UserInfoURL: base + "/userinfo",
	}, "").Exchange(ctx, "c0de", "")
	return err
}

func TestProviderRedirectToPlainHTTPIsRefused(t *testing.T) {
	const to = "http://provider.invalid/moved?back=t0ken"
	for _, tc := range []struct {
		name, moved string
		status      int
	}{
		{"token, body resent", "/token", http.StatusTemporaryRedirect},
		{"token, found", "/token", http.StatusFound},
		{"userinfo", "/userinfo", http.StatusFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, ctx := redirectingProvider(t, tc.moved, to, tc.status)
			err := signInAt(ctx, srv.URL)
			if !errors.Is(err, ErrPlainHTTPRedirect) {
				t.Fatalf("err = %v, want ErrPlainHTTPRedirect", err)
			}
			for _, secret := range []string{"t0ken", "c0de", "s3cret", "provider.invalid"} {
				if strings.Contains(err.Error(), secret) {
					t.Errorf("err %q quotes %q", err, secret)
				}
			}
		})
	}
	t.Run("discovery", func(t *testing.T) {
		srv, _ := redirectingProvider(t, "/.well-known/openid-configuration", to, http.StatusFound)
		if _, err := DiscoverOIDC(context.Background(), srv.Client(), srv.URL); !errors.Is(err, ErrPlainHTTPRedirect) || !errors.Is(err, ErrIssuerUnread) {
			t.Errorf("err = %v", err)
		}
	})
}

func TestProviderRedirectsStillFollowed(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/on":
			http.Redirect(w, r, "http://provider.invalid/", http.StatusFound)
		default:
			_, _ = w.Write([]byte(`{"sub":"1","email":"a@b.c","email_verified":true}`))
		}
	}))
	defer plain.Close()

	t.Run("https to http on localhost", func(t *testing.T) {
		srv, ctx := redirectingProvider(t, "/userinfo", plain.URL+"/userinfo", http.StatusFound)
		if err := signInAt(ctx, srv.URL); err != nil {
			t.Error(err)
		}
	})
	t.Run("not on from localhost to plain http", func(t *testing.T) {
		srv, ctx := redirectingProvider(t, "/userinfo", plain.URL+"/on", http.StatusFound)
		if err := signInAt(ctx, srv.URL); !errors.Is(err, ErrPlainHTTPRedirect) {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("nor from an address set to localhost", func(t *testing.T) {
		local := httptest.NewServer(http.RedirectHandler("http://provider.invalid/", http.StatusTemporaryRedirect))
		defer local.Close()
		if err := signInAt(context.Background(), local.URL); !errors.Is(err, ErrPlainHTTPRedirect) {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("a loop still ends", func(t *testing.T) {
		srv, ctx := redirectingProvider(t, "/userinfo", "/userinfo", http.StatusFound)
		if err := signInAt(ctx, srv.URL); !errors.Is(err, errRedirects) {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("the client's own rule still holds", func(t *testing.T) {
		own := errors.New("own")
		c := ProviderClient(&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return own }})
		req := httptest.NewRequest(http.MethodGet, "https://provider.invalid/", nil)
		if err := c.CheckRedirect(req, nil); err != own {
			t.Errorf("err = %v", err)
		}
	})
}

func TestProviderErrorKeepsNoneOfTheProvidersWords(t *testing.T) {
	refused := func(code string) error {
		return &oauth2.RetrieveError{Response: &http.Response{StatusCode: 400}, ErrorCode: code, ErrorDescription: "s3cret", Body: []byte("s3cret")}
	}
	for _, tc := range []struct {
		in   error
		want string
	}{
		{refused("invalid_client"), "status 400: invalid_client"},
		{refused("s3cret"), "status 400"},
		{refused(""), "status 400"},
		{&url.Error{Op: "Get", URL: "https://x/?s3cret", Err: context.DeadlineExceeded}, context.DeadlineExceeded.Error()},
		{&url.Error{Op: "Get", URL: "https://x/", Err: &tls.CertificateVerificationError{Err: errors.New("s3cret")}}, errProviderCert.Error()},
		{&url.Error{Op: "Get", URL: "https://x/", Err: &net.OpError{Op: "dial", Err: errors.New("s3cret")}}, errProviderConn.Error()},
		{&url.Error{Op: "Get", URL: "https://x/", Err: io.EOF}, errProviderConn.Error()},
		{&url.Error{Op: "Get", URL: "https://x/", Err: io.ErrUnexpectedEOF}, errProviderConn.Error()},
		{&url.Error{Op: "Get", URL: "https://x/", Err: os.ErrDeadlineExceeded}, errProviderConn.Error()},
		{&url.Error{Op: "Get", URL: "https://x/", Err: http.ErrSchemeMismatch}, errProviderConn.Error()},
		{errors.New("failed to parse Location header s3cret"), errProviderAnswer.Error()},
	} {
		if got := providerError(tc.in).Error(); got != tc.want {
			t.Errorf("providerError(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
