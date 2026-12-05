// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package server

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/mustafaturan/monoflake"
	"gopkg.in/yaml.v3"
)

// The yaml takes a list or, from the env var, the names comma separated.
func TestAllowedHostsUnmarshalYAML(t *testing.T) {
	for _, tt := range []struct {
		doc  string
		want []string
	}{
		{`h: ""`, nil},
		{`h: " a.example.com , ,*.example.com "`, []string{"a.example.com", "*.example.com"}},
		{"h: [a.example.com, ' ', b.example.com]", []string{"a.example.com", "b.example.com"}},
	} {
		var v struct {
			H AllowedHosts `yaml:"h"`
		}
		if err := yaml.Unmarshal([]byte(tt.doc), &v); err != nil {
			t.Fatalf("%s: %v", tt.doc, err)
		}
		if !slices.Equal(v.H, tt.want) {
			t.Errorf("%s gave %q, want %q", tt.doc, v.H, tt.want)
		}
	}
	for _, doc := range []string{"h: [[a]]", "h: {a: b}"} {
		var v struct {
			H AllowedHosts `yaml:"h"`
		}
		if err := yaml.Unmarshal([]byte(doc), &v); err == nil {
			t.Errorf("%s: want an error", doc)
		}
	}
}

// A port, scheme, path or misplaced wildcard stops startup.
func TestCheckAllowedHosts(t *testing.T) {
	if err := CheckAllowedHosts([]string{"192.168.1.5", "Agentrq.Internal", "*.example.com"}); err != nil {
		t.Errorf("valid hosts: %v", err)
	}
	for _, bad := range []string{"https://example.com", "example.com:8080", "example.com/x", "user@example.com", "*", "*.", "*.com", "a.*.example.com", "[::1]", "exa mple.com"} {
		err := CheckAllowedHosts([]string{bad})
		if err == nil || !strings.HasPrefix(err.Error(), "app.allowedHosts: ") {
			t.Errorf("%q: err = %v", bad, err)
		}
	}
	if _, err := New(Params{Config: Config{AllowedHosts: []string{"https://example.com"}}}); err == nil {
		t.Error("New took a bad allowed host")
	}
}

// An allowed host is served like the domain; a wildcard covers subdomains
// only, and nothing else is let in. A wildcard over the domain leaves the
// MCP hosts their routing.
func TestServeHTTPAllowedHosts(t *testing.T) {
	router := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("path:" + r.URL.Path))
	})
	s, err := New(Params{
		Config: Config{Domain: "example.com", AllowedHosts: []string{"192.168.1.5", "AgentRQ.internal", "*.corp.test", "*.example.com"}},
		Router: router,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		host string
		want int
		path string
	}{
		{"192.168.1.5:3000", http.StatusOK, "/api/x"},
		{"agentrq.internal", http.StatusOK, "/api/x"},
		{"a.corp.test", http.StatusOK, "/api/x"},
		{"a.b.corp.test", http.StatusOK, "/api/x"},
		{"docs.example.com", http.StatusOK, "/api/x"},
		{"1.mcp.example.com", http.StatusOK, "/mcp/" + monoflake.ID(1).String() + "/api/x"},
		{"corp.test", http.StatusNotFound, ""},
		{"evilcorp.test", http.StatusNotFound, ""},
		{"192.168.1.6", http.StatusNotFound, ""},
	} {
		rr := httptest.NewRecorder()
		s.(*service).ServeHTTP(rr, httptest.NewRequest("GET", "http://"+tt.host+"/api/x", nil))
		if rr.Code != tt.want {
			t.Errorf("%s: status %d, want %d (%s)", tt.host, rr.Code, tt.want, rr.Body)
		}
		if tt.want == http.StatusOK && rr.Body.String() != "path:"+tt.path {
			t.Errorf("%s: body %q", tt.host, rr.Body)
		}
	}
}
