// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package hosts

import (
	"net/http/httptest"
	"testing"
)

func TestKindOwn(t *testing.T) {
	for k, want := range map[Kind]bool{
		NotOurs: false, Unchecked: false, GoneMCP: false, Allowed: false, OtherRegion: false,
		Domain: true, App: true, CoreMCP: true,
	} {
		if k.Own() != want {
			t.Errorf("Kind %d Own() = %v, want %v", k, !want, want)
		}
	}
}

func TestOwnHostMark(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	if IsOwnHost(r) {
		t.Fatal("an unmarked request is the deployment's own")
	}
	if !IsOwnHost(r.WithContext(WithOwnHost(r.Context()))) {
		t.Fatal("a marked request is not the deployment's own")
	}
}

func TestProxied(t *testing.T) {
	for _, tt := range []struct {
		domain, baseURL, host string
		want                  bool
	}{
		{"example.com", "https://app.example.com", "mcp.example.com", true},
		{"example.com", "https://app.example.com", "mcp.example.com:9999", false},
		// The scheme's own port is the same address as none.
		{"example.com", "https://app.example.com", "mcp.example.com:443", true},
		{"example.com", "https://app.example.com", "mcp.example.com:80", false},
		{"example.com", "http://app.example.com", "mcp.example.com:80", true},
		{"example.com", "http://app.example.com", "mcp.example.com:443", false},
		{"example.com", "https://app.example.com", "mcp.example.com:4430", false},
		{"example.com", "https://app.example.com", "mcp.example.com:44", false},
		{"example.com", "https://app.example.com:8443", "mcp.example.com:443", true},
		{"example.com", "https://app.example.com:8443", "app.example.com:8443", true},
		{"example.com", "https://app.example.com:8443", "mcp.example.com", true},
		{"example.com", "https://app.example.com:8443", "app.example.com:2026", false},
		{"localhost", "http://localhost:2026", "mcp.localhost", false},
		{"", "", "mcp.example.com", false},
	} {
		if got := (Deployment{Domain: tt.domain, BaseURL: tt.baseURL}).Proxied(tt.host); got != tt.want {
			t.Errorf("domain %q, BaseURL %s, Host %s: Proxied %v, want %v", tt.domain, tt.baseURL, tt.host, got, tt.want)
		}
	}
}
