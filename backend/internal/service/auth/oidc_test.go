// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDiscoverOIDC(t *testing.T) {
	var body string
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/realm/.well-known/openid-configuration" {
			t.Errorf("asked for %s", r.URL.Path)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	issuer := srv.URL + "/realm"
	endpoints := `"authorization_endpoint":"https://id.example/a","token_endpoint":"https://id.example/t","userinfo_endpoint":"https://id.example/u"`

	for _, tc := range []struct {
		name, issuer, body string
		status             int
		want               error
	}{
		{"an issuer", issuer, `{"issuer":"` + issuer + `",` + endpoints + `}`, 200, nil},
		{"a slash apart", issuer + "/", `{"issuer":"` + issuer + `",` + endpoints + `}`, 200, nil},
		{"not found", issuer, ``, 404, ErrIssuerUnread},
		{"not json", issuer, `<html>`, 200, ErrIssuerUnread},
		{"another issuer's", issuer, `{"issuer":"https://evil.example",` + endpoints + `}`, 200, ErrIssuerMismatch},
		{"no userinfo", issuer, `{"issuer":"` + issuer + `","authorization_endpoint":"https://id.example/a","token_endpoint":"https://id.example/t"}`, 200, ErrIssuerEndpoints},
		{"plain http", "http://id.example", ``, 200, ErrIssuerURL},
		{"a query", issuer + "?a=b", ``, 200, ErrIssuerURL},
		{"a password", "https://u:p@id.example", ``, 200, ErrIssuerURL},
		{"not a URL", "https://%zz", ``, 200, ErrIssuerURL},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body, status = tc.body, tc.status
			got, err := DiscoverOIDC(context.Background(), srv.Client(), tc.issuer)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if tc.want == nil && got != (OIDCEndpoints{AuthURL: "https://id.example/a", TokenURL: "https://id.example/t", UserInfoURL: "https://id.example/u"}) {
				t.Errorf("endpoints = %+v", got)
			}
		})
	}

	srv.Close()
	if _, err := DiscoverOIDC(context.Background(), http.DefaultClient, issuer); !errors.Is(err, ErrIssuerUnread) {
		t.Errorf("a server that is down: err = %v", err)
	}
}
