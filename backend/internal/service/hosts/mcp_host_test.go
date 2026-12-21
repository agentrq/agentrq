// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package hosts

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// Every Deployment method, with MCPHost empty (today's hosts), set to the web
// app's own host, and set to a host of its own.
func TestMCPHostDeployment(t *testing.T) {
	base := Deployment{Domain: "example.com", BaseURL: "https://agentrq.example.com", Secure: true}
	same, own := base, base
	same.MCPHost = "agentrq.example.com"
	own.MCPHost = "agents.example.com"
	for _, tt := range []struct {
		name string
		d    Deployment
		// what each method gives, the lists space separated
		appOrigins, signInURLs, ownAppURL, ownHosts, coreMCP, workspaceMCP, coreMCPHosts, certNames string
		mcpHosts, notMCPHosts                                                                       []string
	}{
		{
			name: "default", d: base,
			appOrigins: "https://agentrq.example.com https://app.example.com", signInURLs: "https://agentrq.example.com", ownAppURL: "https://agentrq.example.com",
			ownHosts: "app.example.com mcp.example.com", coreMCP: "https://mcp.example.com/mcp", workspaceMCP: "https://mcp.example.com/mcp/workspace",
			coreMCPHosts: "mcp.example.com", certNames: "app.example.com mcp.example.com",
			mcpHosts: []string{"mcp.example.com", "mcp.proxied.test:8443", "eu.mcp.example.com"}, notMCPHosts: []string{"agentrq.example.com", "agents.example.com"},
		},
		{
			name: "the web app's host", d: same,
			appOrigins: "https://agentrq.example.com", signInURLs: "https://agentrq.example.com", ownAppURL: "https://agentrq.example.com",
			ownHosts: "agentrq.example.com", coreMCP: "https://agentrq.example.com/mcp", workspaceMCP: "https://agentrq.example.com/mcp/workspace",
			coreMCPHosts: "", certNames: "agentrq.example.com",
			notMCPHosts: []string{"agentrq.example.com", "mcp.example.com", "agents.example.com"},
		},
		{
			name: "a host of its own", d: own,
			appOrigins: "https://agentrq.example.com", signInURLs: "https://agentrq.example.com", ownAppURL: "https://agentrq.example.com",
			ownHosts: "agentrq.example.com agents.example.com", coreMCP: "https://agents.example.com/mcp", workspaceMCP: "https://agents.example.com/mcp/workspace",
			coreMCPHosts: "agents.example.com", certNames: "agentrq.example.com agents.example.com",
			mcpHosts: []string{"agents.example.com", "AGENTS.example.com:443"}, notMCPHosts: []string{"agentrq.example.com", "mcp.example.com"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d := tt.d
			for _, c := range []struct{ method, got, want string }{
				{"AppURL", d.AppURL(), "https://agentrq.example.com"},
				{"AppOrigins", strings.Join(d.AppOrigins(), " "), tt.appOrigins},
				{"SignInOrigin", d.SignInOrigin("agentrq.example.com"), ""},
				{"SignInURLs", strings.Join(d.SignInURLs(), " "), tt.signInURLs},
				{"OwnAppURL", d.OwnAppURL(), tt.ownAppURL},
				{"LicenseDomain", d.LicenseDomain(), "example.com"},
				{"DefaultAppURL", d.DefaultAppURL(), ""},
				{"RegionAppURL", d.RegionAppURL(""), "https://agentrq.example.com"},
				{"OwnHosts", strings.Join(d.OwnHosts(), " "), tt.ownHosts},
				{"CoreMCPURL", d.CoreMCPURL(), tt.coreMCP},
				{"WorkspaceMCPURL", d.WorkspaceMCPURL(), tt.workspaceMCP},
				{"CoreMCPHosts", strings.Join(d.CoreMCPHosts(), " "), tt.coreMCPHosts},
				{"CertNames", strings.Join(d.CertNames(), " "), tt.certNames},
			} {
				if c.got != c.want {
					t.Errorf("%s = %q, want %q", c.method, c.got, c.want)
				}
			}
			for _, name := range strings.Fields(tt.certNames) {
				if !d.CertCovers(strings.ToUpper(name)) {
					t.Errorf("CertCovers(%q) = false", name)
				}
			}
			for _, h := range tt.mcpHosts {
				if !d.IsMCPHost(h) {
					t.Errorf("IsMCPHost(%q) = false", h)
				}
			}
			for _, h := range tt.notMCPHosts {
				if d.IsMCPHost(h) {
					t.Errorf("IsMCPHost(%q) = true", h)
				}
			}
			if !d.Proxied("agentrq.example.com") || d.Proxied("agentrq.example.com:8080") {
				t.Error("Proxied changed")
			}
		})
	}
}

// With MCPHost set, nothing at app.<domain> or mcp.<domain> is the server's.
func TestMCPHostCertCovers(t *testing.T) {
	for _, d := range []Deployment{
		{Domain: "example.com", BaseURL: "https://agentrq.example.com", MCPHost: "agentrq.example.com"},
		{Domain: "example.com", BaseURL: "https://agentrq.example.com", MCPHost: "agents.example.com"},
	} {
		for _, host := range []string{"app.example.com", "mcp.example.com", "1.mcp.example.com", "example.com", ""} {
			if d.CertCovers(host) {
				t.Errorf("%s: CertCovers(%q) = true", d.MCPHost, host)
			}
		}
	}
}

// The web app's host keeps its port and scheme in the MCP URLs it serves.
func TestMCPHostOnTheWebAppsHostKeepsItsPort(t *testing.T) {
	d := Deployment{Domain: "example.com", BaseURL: "http://agentrq.example.com:8080", MCPHost: "agentrq.example.com"}
	if got, want := d.CoreMCPURL(), "http://agentrq.example.com:8080/mcp"; got != want {
		t.Errorf("CoreMCPURL = %q, want %q", got, want)
	}
	if got := d.OwnHosts(); !slices.Equal(got, []string{"agentrq.example.com"}) {
		t.Errorf("OwnHosts = %q", got)
	}
}

// A host of its own is served on BaseURL's port, by the same listener.
func TestMCPHostOfItsOwnKeepsThePort(t *testing.T) {
	d := Deployment{Domain: "example.com", BaseURL: "https://agentrq.example.com:8443", MCPHost: "agents.example.com"}
	if got, want := d.WorkspaceMCPURL(), "https://agents.example.com:8443/mcp/workspace"; got != want {
		t.Errorf("WorkspaceMCPURL = %q, want %q", got, want)
	}
}

// Behind a proxy that says nothing of the scheme, the deployment's own hosts
// are https when BaseURL is, as mcp.<domain> always was; other hosts, and
// every host without MCPHost, are as Origin has them.
func TestMCPHostOrigin(t *testing.T) {
	https := Deployment{Domain: "example.com", BaseURL: "https://agentrq.example.com", MCPHost: "agents.example.com"}
	http := https
	http.BaseURL = "http://agentrq.example.com"
	same := https
	same.MCPHost = "agentrq.example.com"
	for _, tt := range []struct {
		d            Deployment
		host         string
		secure       bool
		want, reason string
	}{
		{https, "agents.example.com", false, "https://agents.example.com", "the MCP host"},
		{https, "AgentRQ.example.com:443", false, "https://AgentRQ.example.com:443", "the web app's host"},
		{same, "agentrq.example.com", false, "https://agentrq.example.com", "the one host"},
		{https, "other.example.com", false, "http://other.example.com", "a host not ours"},
		{https, "other.example.com", true, "https://other.example.com", "a host not ours over https"},
		{http, "agents.example.com", false, "http://agents.example.com", "a plain-http BaseURL"},
		{Deployment{Domain: "example.com", BaseURL: "https://app.example.com"}, "agentrq.example.com", false, "http://agentrq.example.com", "no MCPHost"},
		{Deployment{Domain: "example.com", BaseURL: "https://app.example.com"}, "mcp.example.com", false, "https://mcp.example.com", "no MCPHost, an mcp. host"},
	} {
		if got := tt.d.Origin(tt.host, tt.secure); got != tt.want {
			t.Errorf("%s: Origin(%q, %v) = %q, want %q", tt.reason, tt.host, tt.secure, got, tt.want)
		}
	}
}

// Without MCPHost, Deployment.Origin is Origin for every host and scheme.
func TestOriginWithoutMCPHostIsOrigin(t *testing.T) {
	for _, d := range []Deployment{{}, {Domain: "example.com", BaseURL: "https://agentrq.example.com", Secure: true}, {Domain: "localhost", BaseURL: "http://localhost:3000"}} {
		for _, host := range []string{"agentrq.example.com", "app.example.com", "mcp.example.com", "1.mcp.example.com", "localhost:3000", "agents.example.com", ""} {
			for _, secure := range []bool{false, true} {
				if got, want := d.Origin(host, secure), Origin(host, secure); got != want {
					t.Errorf("%+v: Origin(%q, %v) = %q, want %q", d, host, secure, got, want)
				}
			}
		}
	}
}

// A local domain, which has no hosts of its own, gets those MCPHost names.
func TestMCPHostOnALocalDomain(t *testing.T) {
	d := Deployment{Domain: "localhost", BaseURL: "http://localhost:3000", MCPHost: "localhost"}
	if got, want := d.CoreMCPURL(), "http://localhost:3000/mcp"; got != want {
		t.Errorf("CoreMCPURL = %q, want %q", got, want)
	}
	if got := d.OwnHosts(); !slices.Equal(got, []string{"localhost"}) {
		t.Errorf("OwnHosts = %q", got)
	}
	if got := d.CoreMCPHosts(); got != nil {
		t.Errorf("CoreMCPHosts = %q", got)
	}
}

func TestMCPHostClassify(t *testing.T) {
	for _, tt := range []struct {
		name    string
		mcpHost string
		want    map[string]Kind
	}{
		{"default", "", map[string]Kind{
			"agentrq.example.com": NotOurs, "app.example.com": App, "mcp.example.com": CoreMCP, "1.mcp.example.com": GoneMCP, "agents.example.com": NotOurs, "example.com": Domain,
		}},
		{"the web app's host", "agentrq.example.com", map[string]Kind{
			"agentrq.example.com": App, "AGENTRQ.example.com:443": App, "app.example.com": NotOurs, "mcp.example.com": NotOurs, "1.mcp.example.com": NotOurs, "example.com": Domain,
		}},
		{"a host of its own", "agents.example.com", map[string]Kind{
			"agentrq.example.com": App, "agents.example.com": CoreMCP, "app.example.com": NotOurs, "mcp.example.com": NotOurs, "1.mcp.example.com": NotOurs, "1.agents.example.com": NotOurs,
		}},
	} {
		s, err := New(Config{Deployment: Deployment{Domain: "example.com", BaseURL: "https://agentrq.example.com", MCPHost: tt.mcpHost}})
		if err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		for host, want := range tt.want {
			if got := s.Classify(host).Kind; got != want {
				t.Errorf("%s: Classify(%q) = %v, want %v", tt.name, host, got, want)
			}
		}
	}
}

// Under a wildcard allowed host, an old workspace host with MCPHost set is an
// allowed host like any other, not a 410.
func TestMCPHostNoGoneMCPUnderAWildcard(t *testing.T) {
	s, err := New(Config{Deployment: Deployment{Domain: "example.com", BaseURL: "https://agentrq.example.com", MCPHost: "agentrq.example.com"}, AllowedHosts: []string{"*.example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Classify("1.mcp.example.com").Kind; got != Allowed {
		t.Errorf("Classify = %v, want Allowed", got)
	}
}

func TestNewRefusesABadMCPHost(t *testing.T) {
	d := Deployment{Domain: "example.com", BaseURL: "https://agentrq.example.com"}
	for _, tt := range []struct {
		name string
		edit func(*Deployment)
		want error
		says []string
	}{
		{"a scheme", func(d *Deployment) { d.MCPHost = "https://agents.example.com" }, ErrMCPHostName, []string{`"https://agents.example.com"`}},
		{"a port", func(d *Deployment) { d.MCPHost = "agents.example.com:8443" }, ErrMCPHostName, nil},
		{"a path", func(d *Deployment) { d.MCPHost = "agents.example.com/mcp" }, ErrMCPHostName, nil},
		{"a wildcard", func(d *Deployment) { d.MCPHost = "*.example.com" }, ErrMCPHostName, nil},
		{"a user", func(d *Deployment) { d.MCPHost = "me@agents.example.com" }, ErrMCPHostName, nil},
		{"a space", func(d *Deployment) { d.MCPHost = "agents example.com" }, ErrMCPHostName, nil},
		{"a region", func(d *Deployment) { d.MCPHost, d.Region = "agentrq.example.com", "us" }, ErrMCPHostRegion, []string{`"agentrq.example.com"`, `"us"`}},
		{"the home region", func(d *Deployment) { d.MCPHost, d.Region, d.Home = "agents.example.com", "us", true }, ErrMCPHostRegion, nil},
		{"a base path", func(d *Deployment) {
			d.MCPHost, d.BaseURL, d.BasePath = "agentrq.example.com", "https://agentrq.example.com/agentrq", "/agentrq"
		}, ErrMCPHostBasePath, []string{`"/agentrq"`}},
		{"an MCP host outside the domain", func(d *Deployment) { d.MCPHost = "agents.example.org" }, ErrMCPHostOutsideDomain, []string{`"agents.example.org"`, `"https://agentrq.example.com"`, `"example.com"`}},
		{"a web app outside the domain", func(d *Deployment) { d.MCPHost, d.BaseURL = "agents.example.com", "https://agentrq.example.org" }, ErrMCPHostOutsideDomain, nil},
		{"a lookalike domain", func(d *Deployment) { d.MCPHost = "agentsexample.com" }, ErrMCPHostOutsideDomain, nil},
		{"an unreadable base URL", func(d *Deployment) { d.MCPHost, d.BaseURL = "agents.example.com", "://agentrq.example.com" }, ErrMCPHostOutsideDomain, nil},
		{"a base path in the base URL alone", func(d *Deployment) {
			d.MCPHost, d.BaseURL = "agentrq.example.com", "https://agentrq.example.com/agentrq/"
		}, ErrMCPHostBasePath, []string{`"/agentrq/"`}},
		{"no domain", func(d *Deployment) { d.MCPHost, d.Domain = "agents.example.com", "" }, ErrMCPHostNoCookieDomain, []string{`"agents.example.com"`, `app.domain ""`}},
		{"a local domain", func(d *Deployment) {
			d.MCPHost, d.Domain, d.BaseURL = "mcp.localhost", "localhost", "http://app.localhost:3000"
		}, ErrMCPHostNoCookieDomain, nil},
		{"an address", func(d *Deployment) { d.MCPHost, d.Domain, d.BaseURL = "10.0.0.2", "10.0.0.1", "http://10.0.0.1" }, ErrMCPHostNoCookieDomain, nil},
		{"a domain with a port", func(d *Deployment) { d.MCPHost, d.Domain = "agents.example.com", "example.com:8443" }, ErrMCPHostNoCookieDomain, nil},
	} {
		d := d
		tt.edit(&d)
		_, err := New(Config{Deployment: d})
		if !errors.Is(err, tt.want) {
			t.Errorf("%s: err = %v, want %v", tt.name, err, tt.want)
			continue
		}
		if !strings.HasPrefix(err.Error(), "mcp.host: ") {
			t.Errorf("%s: %q names no setting", tt.name, err)
		}
		for _, s := range tt.says {
			if !strings.Contains(err.Error(), s) {
				t.Errorf("%s: %q does not say %s", tt.name, err, s)
			}
		}
	}
}

func TestNewTakesAGoodMCPHost(t *testing.T) {
	for _, d := range []Deployment{
		{Domain: "example.com", BaseURL: "https://agentrq.example.com", MCPHost: "agentrq.example.com"},
		// One host needs no domain around it: no cookie has to cross hosts.
		{Domain: "example.com", BaseURL: "https://agentrq.example.org", MCPHost: "agentrq.example.org"},
		{Domain: "example.com", BaseURL: "https://example.com", MCPHost: "agents.example.com"},
		{Domain: "example.com", BaseURL: "https://agentrq.example.com", MCPHost: "example.com"},
		{Domain: "example.com", BaseURL: "https://agentrq.example.com/agentrq", BasePath: "/agentrq", MCPHost: "agents.example.com"},
	} {
		if _, err := New(Config{Deployment: d}); err != nil {
			t.Errorf("%+v: %v", d, err)
		}
	}
}

// Without MCPHost, IsMCPHost is IsMCP for every host, whatever the domain.
func TestIsMCPHostWithoutMCPHostIsIsMCP(t *testing.T) {
	for _, d := range []Deployment{{}, {Domain: "example.com", BaseURL: "https://agentrq.example.com"}, {Domain: "localhost", BaseURL: "http://localhost:3000"}, {Domain: "example.com", Region: "us", Home: true}} {
		for _, host := range []string{"mcp.example.com", "MCP.example.com:443", "eu.mcp.example.com", "1.mcp.example.com", "mcp.proxied.test:8443", "mcp", "app.example.com", "agentrq.example.com", "localhost:3000", "mcpx.example.com", ""} {
			if got, want := d.IsMCPHost(host), IsMCP(host); got != want {
				t.Errorf("%+v: IsMCPHost(%q) = %v, IsMCP = %v", d, host, got, want)
			}
		}
	}
}
