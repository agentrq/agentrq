// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"golang.org/x/oauth2"
)

// fakeProvider stands in for a provider's token and userinfo hosts: the oauth2
// package is handed a client, through the context, whose transport sends every
// request to this server, keeping the host it was meant for in X-Original-Host.
type fakeProvider struct {
	server *httptest.Server

	mu     sync.Mutex
	routes map[string]http.HandlerFunc // "host/path" -> handler
}

func newFakeProvider(t *testing.T) *fakeProvider {
	t.Helper()
	p := &fakeProvider{routes: map[string]http.HandlerFunc{}}
	p.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get("X-Original-Host") + r.URL.Path
		p.mu.Lock()
		h, ok := p.routes[key]
		p.mu.Unlock()
		if !ok {
			t.Errorf("unexpected request to %s", key)
			http.NotFound(w, r)
			return
		}
		h(w, r)
	}))
	t.Cleanup(p.server.Close)
	return p
}

func (p *fakeProvider) handle(hostPath string, h http.HandlerFunc) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.routes[hostPath] = h
}

func (p *fakeProvider) RoundTrip(req *http.Request) (*http.Response, error) {
	out := req.Clone(req.Context())
	out.Header.Set("X-Original-Host", req.URL.Host)
	out.URL.Scheme = "http"
	out.URL.Host = strings.TrimPrefix(p.server.URL, "http://")
	out.Host = ""
	return http.DefaultTransport.RoundTrip(out)
}

// ctx returns a context that makes the oauth2 package use this fake for the
// token exchange and for the client it builds from the token.
func (p *fakeProvider) ctx() context.Context {
	return context.WithValue(context.Background(), oauth2.HTTPClient, &http.Client{Transport: p})
}

// A sign-in sent back to another of the app's addresses names that one at
// both ends: the provider refuses a code exchanged for any other.
func TestOAuth2SendsTheCallbackItWasGiven(t *testing.T) {
	const at, configured = "https://app.example.com/auth/admin/callback", "https://us.app.example.com/cb"
	svc := NewOAuth2(validProvider(), configured)
	u, err := url.Parse(svc.GetAuthURL("st", at))
	if err != nil || u.Query().Get("redirect_uri") != at {
		t.Errorf("auth URL = %v (%v), want redirect_uri %s", u, err, at)
	}
	if u, _ := url.Parse(svc.GetAuthURL("st", "")); u.Query().Get("redirect_uri") != configured {
		t.Errorf("auth URL with none = %s, want the configured callback", u)
	}

	p := newFakeProvider(t)
	p.handle("gitlab.example/oauth/token", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil || r.Form.Get("redirect_uri") != at {
			t.Errorf("token redirect_uri = %q (%v), want %s", r.Form.Get("redirect_uri"), err, at)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"t","token_type":"bearer"}`))
	})
	p.handle("gitlab.example/oauth/userinfo", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"email":"o@example.com","email_verified":true}`))
	})
	if _, err := svc.Exchange(p.ctx(), "code", at); err != nil {
		t.Fatalf("Exchange: %v", err)
	}
}
