// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package hosts

import (
	"errors"
	"slices"
	"testing"
)

func TestClassify(t *testing.T) {
	full := Config{
		Deployment:   Deployment{Domain: "Example.com"},
		ProxyDomain:  "Proxy.test",
		AllowedHosts: []string{"192.168.1.5", "AgentRQ.internal", "*.corp.test", "*.example.com"},
	}
	domainOnly := Config{Deployment: Deployment{Domain: "example.com"}}
	region := Config{Deployment: Deployment{Domain: "example.com", Region: "us"}}
	for _, tt := range []struct {
		name string
		cfg  Config
		host string
		want Match
	}{
		{"no domain", Config{}, "Anything.test:80", Match{Kind: Unchecked, Host: "anything.test"}},
		{"localhost", full, "localhost:3000", Match{Kind: Unchecked, Host: "localhost"}},
		{"loopback", full, "127.0.0.1:3000", Match{Kind: Unchecked, Host: "127.0.0.1"}},
		{"a name starting with localhost", full, "localhost.evil.test:3000", Match{Host: "localhost.evil.test"}},
		{"a name starting with the loopback address", full, "127.0.0.1.evil.test", Match{Host: "127.0.0.1.evil.test"}},
		{"ngrok free", full, "ab-1.ngrok-free.app", Match{Kind: Unchecked, Host: "ab-1.ngrok-free.app"}},
		{"ngrok", full, "ab1.ngrok.io", Match{Kind: Unchecked, Host: "ab1.ngrok.io"}},
		{"ngrok's own name", full, "ngrok.io", Match{Host: "ngrok.io"}},

		{"bare domain", full, "EXAMPLE.com:443", Match{Kind: Domain, Host: "example.com"}},
		{"proxy domain", full, "proxy.test", Match{Kind: Domain, Host: "proxy.test"}},
		{"under the proxy domain", full, "app.proxy.test", Match{Host: "app.proxy.test"}},
		{"no proxy domain", domainOnly, "", Match{}},
		{"app", full, "App.Example.com:3000", Match{Kind: App, Host: "app.example.com"}},
		{"core MCP", full, "MCP.example.com", Match{Kind: CoreMCP, Host: "mcp.example.com"}},

		{"workspace", full, "qglj.mcp.example.com", Match{Kind: WorkspaceMCP, Host: "qglj.mcp.example.com", Label: "qglj", WorkspaceID: 1234567}},
		{"workspace, upper case and port", full, "QGLJ.mcp.example.com:443", Match{Kind: WorkspaceMCP, Host: "qglj.mcp.example.com", Label: "qglj", WorkspaceID: 1234567}},
		{"bad base36", full, "not-an-id.mcp.example.com", Match{Kind: BadWorkspaceMCP, Host: "not-an-id.mcp.example.com", Label: "not-an-id"}},
		{"two labels", full, "a.b.mcp.example.com", Match{Kind: BadWorkspaceMCP, Host: "a.b.mcp.example.com", Label: "a.b"}},
		{"no label", full, ".mcp.example.com", Match{Kind: BadWorkspaceMCP, Host: ".mcp.example.com"}},
		{"base36 past int64", full, "zzzzzzzzzzzzzz.mcp.example.com", Match{Kind: BadWorkspaceMCP, Host: "zzzzzzzzzzzzzz.mcp.example.com", Label: "zzzzzzzzzzzzzz"}},
		{"another domain's workspace", full, "1.mcp.example.org", Match{Host: "1.mcp.example.org"}},

		{"allowed IP", full, "192.168.1.5:3000", Match{Kind: Allowed, Host: "192.168.1.5"}},
		{"allowed name", full, "agentrq.internal", Match{Kind: Allowed, Host: "agentrq.internal"}},
		{"allowed wildcard", full, "a.b.corp.test", Match{Kind: Allowed, Host: "a.b.corp.test"}},
		{"wildcard over the domain", full, "docs.example.com", Match{Kind: Allowed, Host: "docs.example.com"}},
		{"the wildcard's own name", full, "corp.test", Match{Host: "corp.test"}},
		{"a longer name", full, "evilcorp.test", Match{Host: "evilcorp.test"}},
		{"not allowed", domainOnly, "docs.example.com", Match{Host: "docs.example.com"}},

		{"region's app", region, "us.app.example.com", Match{Kind: App, Host: "us.app.example.com"}},
		{"region's core MCP", region, "us.mcp.example.com", Match{Kind: CoreMCP, Host: "us.mcp.example.com"}},
		{"another region's app", region, "eu.app.example.com", Match{Host: "eu.app.example.com"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, err := New(tt.cfg)
			if err != nil {
				t.Fatal(err)
			}
			if got := s.Classify(tt.host); got != tt.want {
				t.Errorf("Classify(%q) = %+v, want %+v", tt.host, got, tt.want)
			}
		})
	}
}

func TestNewRefusesABadAllowedHost(t *testing.T) {
	_, err := New(Config{AllowedHosts: []string{"https://example.com"}})
	if !errors.Is(err, ErrNotHostName) {
		t.Fatalf("err = %v, want ErrNotHostName", err)
	}
	const want = `app.allowedHosts: "https://example.com" is not a host name like agentrq.example.com or *.example.com`
	if err.Error() != want {
		t.Errorf("err = %q, want %q", err, want)
	}
}

func TestURLs(t *testing.T) {
	for _, tt := range []struct {
		d                          Deployment
		app, core, workspace, host string
	}{
		{Deployment{Domain: "example.com", BaseURL: "https://app.example.com", Secure: true}, "https://app.example.com", "https://mcp.example.com/mcp", "https://mcp.example.com/mcp/workspace", "mcp.example.com"},
		{Deployment{Domain: "example.com", BaseURL: "https://example.com"}, "https://example.com", "https://mcp.example.com/mcp", "https://mcp.example.com/mcp/workspace", "mcp.example.com"},
		{Deployment{Domain: "example.com", BaseURL: "http://example.com"}, "http://example.com", "http://mcp.example.com/mcp", "http://mcp.example.com/mcp/workspace", "mcp.example.com"},
		{Deployment{BaseURL: "http://localhost:3000"}, "http://localhost:3000", "http://localhost:3000/mcp", "http://localhost:3000/mcp/workspace", ""},
		{Deployment{Domain: "localhost", BaseURL: "http://localhost:3000"}, "http://localhost:3000", "http://localhost:3000/mcp", "http://localhost:3000/mcp/workspace", ""},
		{Deployment{Domain: "127.0.0.1", BaseURL: "http://127.0.0.1:3000"}, "http://127.0.0.1:3000", "http://127.0.0.1:3000/mcp", "http://127.0.0.1:3000/mcp/workspace", ""},
		{Deployment{Domain: "example.com", BaseURL: "https://us.app.example.com", Secure: true, Region: "us"}, "https://us.app.example.com", "https://us.mcp.example.com/mcp", "https://us.mcp.example.com/mcp/workspace", "us.mcp.example.com"},
	} {
		if got := tt.d.AppURL(); got != tt.app {
			t.Errorf("%+v: AppURL = %q, want %q", tt.d, got, tt.app)
		}
		if got := tt.d.CoreMCPURL(); got != tt.core {
			t.Errorf("%+v: CoreMCPURL = %q, want %q", tt.d, got, tt.core)
		}
		if got := tt.d.WorkspaceMCPURL(); got != tt.workspace {
			t.Errorf("%+v: WorkspaceMCPURL = %q, want %q", tt.d, got, tt.workspace)
		}
		if got := tt.d.CoreMCPHost(); got != tt.host {
			t.Errorf("%+v: CoreMCPHost = %q, want %q", tt.d, got, tt.host)
		}
	}
}

func TestCertificateNames(t *testing.T) {
	d := Deployment{Domain: "Example.com"}
	if got, want := d.CertNames(), []string{"app.example.com", "mcp.example.com", "*.mcp.example.com"}; !slices.Equal(got, want) {
		t.Errorf("CertNames = %q, want %q", got, want)
	}
	for host, want := range map[string]bool{
		"APP.example.com":           true,
		"mcp.example.com":           true,
		"1.mcp.example.com":         true,
		"not-an-id.mcp.example.com": true,
		"example.com":               false,
		"docs.example.com":          false,
		"evilapp.example.com":       false,
		"app.example.com.evil.test": false,
		"":                          false,
	} {
		if got := d.CertCovers(host); got != want {
			t.Errorf("CertCovers(%q) = %v, want %v", host, got, want)
		}
	}
}

// What a request's host looks like, whatever the configured domain.
func TestRequestHost(t *testing.T) {
	for _, tt := range []struct {
		host           string
		mcp, workspace bool
		id             int64
		origin         string
	}{
		{"app.example.com", false, false, 0, "http://app.example.com"},
		{"localhost:3000", false, false, 0, "http://localhost:3000"},
		{"mcp.example.com", true, false, 0, "https://mcp.example.com"},
		{"qglj.mcp.example.com:443", true, true, 1234567, "https://qglj.mcp.example.com:443"},
		{"zz!.mcp.example.com", true, true, 0, "https://zz!.mcp.example.com"},
		{"1.mcp", false, false, 0, "http://1.mcp"},
	} {
		if got := IsMCP(tt.host); got != tt.mcp {
			t.Errorf("IsMCP(%q) = %v", tt.host, got)
		}
		if got := IsWorkspaceMCP(tt.host); got != tt.workspace {
			t.Errorf("IsWorkspaceMCP(%q) = %v", tt.host, got)
		}
		if got := WorkspaceID(tt.host); got != tt.id {
			t.Errorf("WorkspaceID(%q) = %d, want %d", tt.host, got, tt.id)
		}
		if got := Origin(tt.host, false); got != tt.origin {
			t.Errorf("Origin(%q) = %q, want %q", tt.host, got, tt.origin)
		}
		if got, want := Origin(tt.host, true), "https://"+tt.host; got != want {
			t.Errorf("Origin(%q) over https = %q, want %q", tt.host, got, want)
		}
	}
}
