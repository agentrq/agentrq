// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package server

import (
	"bytes"
	"crypto/x509"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/hosts"

	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"
)

func TestServeHTTP(t *testing.T) {
	mockRouter := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "path:%s", r.URL.Path)
	})

	cfg := Config{
		Config: onDomain("example.com"),
	}
	s, _ := New(Params{Config: cfg, Router: mockRouter})

	tests := []struct {
		name       string
		host       string
		path       string
		wantStatus int
		wantBody   string
	}{
		{
			name:       "AppDomain",
			host:       "app.example.com",
			path:       "/api/tasks",
			wantStatus: http.StatusOK,
			wantBody:   "path:/api/tasks",
		},
		{
			name:       "WorkspaceSubdomain",
			host:       "1.mcp.example.com",
			path:       "/",
			wantStatus: http.StatusGone,
			wantBody:   "mcp.example.com/mcp/workspace, with the same token",
		},
		{
			name:       "UnauthorizedHost",
			host:       "attacker.com",
			path:       "/",
			wantStatus: http.StatusNotFound,
			wantBody:   "Host attacker.com not allowed",
		},
		{
			name:       "CoreMCPHost",
			host:       "mcp.example.com",
			path:       "/mcp",
			wantStatus: http.StatusOK,
			wantBody:   "path:/mcp",
		},
		{
			name:       "LocalhostAllowed",
			host:       "localhost:8080",
			path:       "/ping",
			wantStatus: http.StatusOK,
			wantBody:   "path:/ping",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "http://"+tt.host+tt.path, nil)
			rr := httptest.NewRecorder()
			s.(*service).ServeHTTP(rr, req)

			if rr.Code != tt.wantStatus {
				t.Errorf("status mismatch: got %v want %v", rr.Code, tt.wantStatus)
			}
			if tt.wantBody != "" && !contains(rr.Body.String(), tt.wantBody) {
				t.Errorf("body mismatch: got %v want %v", rr.Body.String(), tt.wantBody)
			}
		})
	}
}

func TestCertificateCoversDomains(t *testing.T) {
	s := &service{}
	cert := &x509.Certificate{
		DNSNames: []string{"app.ex.com", "mcp.ex.com", "*.mcp.ex.com"},
	}

	tests := []struct {
		name    string
		domains []string
		want    bool
	}{
		{
			name:    "MatchAll",
			domains: []string{"app.ex.com", "mcp.ex.com", "*.mcp.ex.com"},
			want:    true,
		},
		{
			name:    "MissingOne",
			domains: []string{"app.ex.com", "mcp.ex.com", "extra.ex.com"},
			want:    false,
		},
		{
			name:    "WildcardMismatch",
			domains: []string{"*.other.ex.com"},
			want:    false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := s.certificateCoversDomains(cert, tt.domains); got != tt.want {
				t.Errorf("got %v want %v", got, tt.want)
			}
		})
	}
}

// helper
func contains(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || (len(substr) > 0 && stringsContains(s, substr)))
}

func stringsContains(s, substr string) bool {
	for i := 0; i < len(s)-len(substr)+1; i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

// A probe addresses the instance by its own IP, which the host check refuses
// once a domain is set, so probes are answered before it.
func TestServeHTTPAnswersProbesBeforeTheHostCheck(t *testing.T) {
	router := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "router")
	})
	probe := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "probe:%s", r.URL.Path)
	})
	s, _ := New(Params{
		Config: Config{Config: onDomain("example.com")},
		Router: router,
		Probes: map[string]http.Handler{"/healthz": probe, "/readyz": probe},
	})

	for path, want := range map[string]string{
		"/healthz":     "probe:/healthz",
		"/readyz":      "probe:/readyz",
		"/healthz/sub": "Host 10.0.0.7 not allowed",
	} {
		rr := httptest.NewRecorder()
		s.(*service).ServeHTTP(rr, httptest.NewRequest("GET", "http://10.0.0.7:8080"+path, nil))
		if rr.Body.String() != want {
			t.Errorf("%s = %q, want %q", path, rr.Body.String(), want)
		}
	}
}

// onDomain is the hosts of a server on domain, in no region.
func onDomain(domain string) hosts.Config {
	return hosts.Config{Deployment: hosts.Deployment{Domain: domain}}
}

// Two servers of one domain: each serves its own hosts and refuses the
// other's, naming its own.
func TestServeHTTPInARegion(t *testing.T) {
	server := func(region string, home bool) http.Handler {
		s, err := New(Params{
			Config: Config{Config: hosts.Config{
				Deployment: hosts.Deployment{Domain: "example.com", BaseURL: "https://" + region + ".app.example.com", Region: region, Home: home},
				Regions:    []string{"us", "eu"},
			}},
			Router: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, r.URL.Path) }),
		})
		if err != nil {
			t.Fatal(err)
		}
		return s.(http.Handler)
	}
	us, eu := server("us", true), server("eu", false)
	const query = "?client_id=a&state=b%20c"
	for _, tt := range []struct {
		to        http.Handler
		url       string
		code      int
		body, loc string
	}{
		{us, "https://us.app.example.com/x", 200, "/x", ""},
		{us, "https://app.example.com/x", 200, "/x", ""},
		{us, "https://us.mcp.example.com/mcp", 200, "/mcp", ""},
		{us, "https://mcp.example.com/mcp", 200, "/mcp", ""},
		{eu, "https://eu.app.example.com/x", 200, "/x", ""},
		{us, "https://eu.mcp.example.com/mcp", 421, "Host eu.mcp.example.com belongs to region eu. This server is region us: use us.mcp.example.com", ""},
		{eu, "https://us.app.example.com/x", 421, "Host us.app.example.com belongs to region us. This server is region eu: use eu.app.example.com", ""},
		{eu, "https://app.example.com/x", 421, "Host app.example.com belongs to the home region. This server is region eu: use eu.app.example.com", ""},

		// The session cookie is the app host's, so authorizing goes on there.
		{eu, "https://eu.mcp.example.com/oauth2/authorize" + query, 302, "", "https://eu.app.example.com/mcp/oauth2/authorize" + query},
		{us, "https://mcp.example.com/mcp/workspace/oauth2/authorize" + query, 302, "", "https://us.app.example.com/mcp/workspace/oauth2/authorize" + query},
		{eu, "https://eu.app.example.com/mcp/oauth2/authorize", 200, "/mcp/oauth2/authorize", ""},
		{eu, "https://eu.mcp.example.com/oauth2/token", 200, "/oauth2/token", ""},
	} {
		rec := httptest.NewRecorder()
		tt.to.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tt.url, nil))
		if rec.Code != tt.code || rec.Header().Get("Location") != tt.loc || tt.body != "" && rec.Body.String() != tt.body {
			t.Errorf("%s: %d %q, location %q", tt.url, rec.Code, rec.Body, rec.Header().Get("Location"))
		}
	}
}

// With no region the cookie reaches the MCP host, which shows its own page.
func TestAuthorizeStaysOnTheMCPHostWithNoRegion(t *testing.T) {
	s, err := New(Params{Config: Config{Config: onDomain("example.com")}, Router: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, r.URL.Path) })})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	s.(http.Handler).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "https://mcp.example.com/oauth2/authorize", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "/oauth2/authorize" {
		t.Errorf("%d %q", rec.Code, rec.Body)
	}
}

// Regions may share a certificate bucket, with certificates for other names.
func TestCertificateFolderPerRegion(t *testing.T) {
	for region, want := range map[string]string{"": "certs/example.com", "eu": "certs/eu.example.com"} {
		s := &service{cfg: Config{Config: hosts.Config{Deployment: hosts.Deployment{Domain: "Example.com", Region: region}}}}
		if got := s.certStoreNamespace(); got != want {
			t.Errorf("region %q: %q, want %q", region, got, want)
		}
	}
}

// Only a request at one of the deployment's own hosts, at no port or
// BaseURL's, reaches the router marked: a reverse proxy may bring it in over
// loopback. A server with no domain or a local one marks none, nor an allowed
// host, which a wildcard may give to others; a rebinding host never reaches
// the router.
func TestServeHTTPMarksTheDeploymentsOwnHosts(t *testing.T) {
	var reached, own bool
	router := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		reached, own = true, hosts.IsOwnHost(r)
	})
	for _, tt := range []struct {
		domain, host       string
		wantReach, wantOwn bool
	}{
		{"example.com", "mcp.example.com", true, true},
		{"example.com", "app.example.com", true, true},
		{"example.com", "example.com", true, true},
		{"example.com", "localhost:2026", true, false},
		{"example.com", "mcp.example.com:9999", true, false},
		// No BaseURL is plain http: its port is the same host as none.
		{"example.com", "mcp.example.com:80", true, true},
		{"example.com", "mcp.example.com:443", true, false},
		{"example.com", "evil.example", false, false},
		{"example.com", "mcp.example.com.evil.example", false, false},
		{"example.com", "evilexample.com", false, false},
		{"example.com", "mcp.example.com.", false, false},
		{"example.com", "127.0.0.2", false, false},
		{"example.com", "192.168.1.5", false, false},
		{"example.com", "[::1]:2026", false, false},
		{"", "evil.example", true, false},
		{"", "mcp.example.com", true, false},
		{"localhost", "mcp.localhost", true, false},
		{"localhost", "app.localhost", true, false},
		{"example.com", "tenant.example.com", true, false},
		{"example.com", "x.ngrok-free.app", true, false},
	} {
		reached, own = false, false
		cfg := onDomain(tt.domain)
		cfg.AllowedHosts = []string{"*.example.com"}
		s, err := New(Params{Config: Config{Config: cfg}, Router: router})
		if err != nil {
			t.Fatal(err)
		}
		s.(*service).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "http://"+tt.host+"/mcp/workspace", nil))
		if reached != tt.wantReach || own != tt.wantOwn {
			t.Errorf("domain %q, Host %s: reached %v own %v, want %v %v", tt.domain, tt.host, reached, own, tt.wantReach, tt.wantOwn)
		}
	}
}

// Every answer but a 404 writes the request's line.
func TestANotFoundIsNotLogged(t *testing.T) {
	var out bytes.Buffer
	old := zlog.Logger
	zlog.Logger = zerolog.New(&out)
	defer func() { zlog.Logger = old }()
	for _, tc := range []struct {
		host   string
		status int
		lines  int
	}{
		{"app.example.com", http.StatusOK, 1},
		{"app.example.com", http.StatusUnauthorized, 1},
		{"app.example.com", http.StatusInternalServerError, 1},
		{"app.example.com", http.StatusNotFound, 0},
		{"attacker.com", http.StatusNotFound, 0},
	} {
		out.Reset()
		s, err := New(Params{
			Config: Config{Config: onDomain("example.com")},
			Router: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(tc.status) }),
		})
		if err != nil {
			t.Fatal(err)
		}
		rr := httptest.NewRecorder()
		s.(*service).ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "http://"+tc.host+"/x", nil))
		if rr.Code != tc.status {
			t.Fatalf("%s = %d, want %d", tc.host, rr.Code, tc.status)
		}
		if got := strings.Count(out.String(), "http request"); got != tc.lines {
			t.Errorf("%s answering %d wrote %d lines, want %d", tc.host, tc.status, got, tc.lines)
		}
	}
}
