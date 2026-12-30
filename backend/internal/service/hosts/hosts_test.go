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

func TestClassify(t *testing.T) {
	full := Config{
		Deployment:   Deployment{Domain: "Example.com"},
		ProxyDomain:  "Proxy.test",
		AllowedHosts: []string{"192.168.1.5", "AgentRQ.internal", "*.corp.test", "*.example.com"},
	}
	domainOnly := Config{Deployment: Deployment{Domain: "example.com"}}
	ids := []string{"us", "eu"}
	home := Config{Deployment: Deployment{Domain: "example.com", BaseURL: "https://app.example.com", Region: "us", Home: true}, Regions: ids, AllowedHosts: []string{"*.example.com"}}
	region := Config{Deployment: Deployment{Domain: "Example.com", BaseURL: "https://eu.app.example.com", Region: "eu"}, Regions: ids, AllowedHosts: []string{"*.example.com"}}
	unlisted := Config{Deployment: Deployment{Domain: "example.com", Region: "us"}}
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

		{"under the MCP host", domainOnly, "qglj.mcp.example.com", Match{Kind: GoneMCP, Host: "qglj.mcp.example.com"}},
		{"under the MCP host, whatever a wildcard allows", full, "qglj.mcp.example.com", Match{Kind: GoneMCP, Host: "qglj.mcp.example.com"}},

		{"allowed IP", full, "192.168.1.5:3000", Match{Kind: Allowed, Host: "192.168.1.5"}},
		{"allowed name", full, "agentrq.internal", Match{Kind: Allowed, Host: "agentrq.internal"}},
		{"allowed wildcard", full, "a.b.corp.test", Match{Kind: Allowed, Host: "a.b.corp.test"}},
		{"wildcard over the domain", full, "docs.example.com", Match{Kind: Allowed, Host: "docs.example.com"}},
		{"the wildcard's own name", full, "corp.test", Match{Host: "corp.test"}},
		{"a longer name", full, "evilcorp.test", Match{Host: "evilcorp.test"}},
		{"not allowed", domainOnly, "docs.example.com", Match{Host: "docs.example.com"}},

		{"home: own app", home, "US.app.example.com:443", Match{Kind: App, Host: "us.app.example.com"}},
		{"home: own core MCP", home, "us.mcp.example.com", Match{Kind: CoreMCP, Host: "us.mcp.example.com"}},
		{"home: the app with no region", home, "app.example.com", Match{Kind: App, Host: "app.example.com"}},
		{"home: core MCP with no region", home, "mcp.example.com", Match{Kind: CoreMCP, Host: "mcp.example.com"}},
		{"home: under its core MCP", home, "qglj.us.mcp.example.com", Match{Kind: GoneMCP, Host: "qglj.us.mcp.example.com"}},
		{"home: another region's app", home, "eu.app.example.com", Match{Kind: OtherRegion, Host: "eu.app.example.com", Region: "eu", OwnHost: "us.app.example.com"}},
		{"home: another region's core MCP, never an allowed host", home, "eu.mcp.example.com", Match{Kind: OtherRegion, Host: "eu.mcp.example.com", Region: "eu", OwnHost: "us.mcp.example.com"}},
		{"home: an allowed host", home, "docs.example.com", Match{Kind: Allowed, Host: "docs.example.com"}},

		{"not home: own app", region, "eu.app.example.com", Match{Kind: App, Host: "eu.app.example.com"}},
		{"not home: own core MCP", region, "eu.mcp.example.com", Match{Kind: CoreMCP, Host: "eu.mcp.example.com"}},
		{"not home: under its core MCP", region, "qglj.eu.mcp.example.com", Match{Kind: GoneMCP, Host: "qglj.eu.mcp.example.com"}},
		{"not home: the home's app", region, "us.app.example.com", Match{Kind: OtherRegion, Host: "us.app.example.com", Region: "us", OwnHost: "eu.app.example.com"}},
		{"not home: the app with no region", region, "app.example.com", Match{Kind: OtherRegion, Host: "app.example.com", OwnHost: "eu.app.example.com"}},
		{"not home: core MCP with no region", region, "mcp.example.com", Match{Kind: OtherRegion, Host: "mcp.example.com", OwnHost: "eu.mcp.example.com"}},
		{"not home: under core MCP with no region", region, "qglj.mcp.example.com", Match{Kind: GoneMCP, Host: "qglj.mcp.example.com"}},
		{"not home: the bare domain", region, "example.com", Match{Kind: Domain, Host: "example.com"}},

		{"a region not listed", unlisted, "eu.app.example.com", Match{Host: "eu.app.example.com"}},
		{"regions of a server in none", Config{Deployment: Deployment{Domain: "example.com"}, Regions: ids}, "eu.app.example.com", Match{Host: "eu.app.example.com"}},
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

// Sign-ins would come back to the other region's server.
func TestNewRefusesAnotherRegionsBaseURL(t *testing.T) {
	for base, refused := range map[string]bool{
		"https://us.app.example.com": true,
		"https://app.example.com":    true,
		"https://eu.app.example.com": false,
		"https://other.test":         false,
		"":                           false,
		"://bad":                     false,
	} {
		_, err := New(Config{Deployment: Deployment{Domain: "example.com", BaseURL: base, Region: "eu"}, Regions: []string{"us", "eu"}})
		if errors.Is(err, ErrBaseURLRegion) != refused {
			t.Errorf("base %q: err = %v, want refused: %v", base, err, refused)
		}
	}
}

func TestAppOrigins(t *testing.T) {
	for _, tt := range []struct {
		name string
		d    Deployment
		want []string
	}{
		{"no region", Deployment{Domain: "Example.com", BaseURL: "https://App.example.com"}, []string{"https://app.example.com"}},
		{"the app at the bare domain", Deployment{Domain: "example.com", BaseURL: "https://example.com"}, []string{"https://example.com", "https://app.example.com"}},
		{"home region", Deployment{Domain: "example.com", BaseURL: "https://us.app.example.com", Region: "us", Home: true}, []string{"https://us.app.example.com", "https://app.example.com"}},
		{"home region, served at the name with no region", Deployment{Domain: "example.com", BaseURL: "https://app.example.com", Region: "us", Home: true}, []string{"https://app.example.com", "https://us.app.example.com"}},
		{"not the home region", Deployment{Domain: "example.com", BaseURL: "https://eu.app.example.com", Region: "eu"}, []string{"https://eu.app.example.com"}},
		{"a base path", Deployment{Domain: "example.com", BaseURL: "https://app.example.com/agentrq"}, []string{"https://app.example.com"}},
		{"local", Deployment{Domain: "localhost", BaseURL: "http://localhost:3000"}, []string{"http://localhost:3000"}},
		{"no domain", Deployment{BaseURL: "http://10.0.0.5:3000"}, []string{"http://10.0.0.5:3000"}},
		{"a base URL with no host", Deployment{Domain: "example.com", BaseURL: "/agentrq", Secure: true}, []string{"https://app.example.com"}},
		{"a port", Deployment{Domain: "example.com", BaseURL: "https://us.app.example.com:8443", Region: "us", Home: true}, []string{"https://us.app.example.com:8443", "https://app.example.com:8443"}},
	} {
		if got := tt.d.AppOrigins(); !slices.Equal(got, tt.want) {
			t.Errorf("%s: AppOrigins = %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestLicenseDomain(t *testing.T) {
	for d, want := range map[string]string{"Example.com": "example.com", "localhost": "", "localhost:3000": "", "127.0.0.1": "", "": ""} {
		if got := (Deployment{Domain: d}).LicenseDomain(); got != want {
			t.Errorf("%q: LicenseDomain = %q, want %q", d, got, want)
		}
	}
}

func TestAppInDomain(t *testing.T) {
	for _, tt := range []struct {
		domain, baseURL string
		want            bool
	}{
		{"Example.com", "https://app.EXAMPLE.com:8443/x", true},
		{"example.com", "https://example.com", true},
		{"example.com", "https://notexample.com", false},
		{"example.com", "https://agents.example.org", false},
		{"example.com", "://", false},
		{"", "https://example.com", false},
	} {
		if got := (Deployment{Domain: tt.domain, BaseURL: tt.baseURL}).AppInDomain(); got != tt.want {
			t.Errorf("%q in %q = %v, want %v", tt.baseURL, tt.domain, got, tt.want)
		}
	}
}

func TestDefaultAppURL(t *testing.T) {
	for _, tt := range []struct {
		d    Deployment
		want string
	}{
		{Deployment{Domain: "example.com", Region: "us", Home: true, Secure: true}, "https://us.app.example.com"},
		{Deployment{Domain: "example.com", Region: "us"}, "http://us.app.example.com"},
		{Deployment{Domain: "example.com"}, ""},
		{Deployment{Domain: "localhost", Region: "us"}, ""},
	} {
		if got := tt.d.DefaultAppURL(); got != tt.want {
			t.Errorf("%+v: DefaultAppURL = %q, want %q", tt.d, got, tt.want)
		}
	}
}

func TestRegionAppURL(t *testing.T) {
	us := Deployment{Domain: "example.com", BaseURL: "https://web.example.com", Region: "us", Home: true}
	for _, tt := range []struct {
		name, region, want string
		d                  Deployment
	}{
		{"its own, at the base URL", "us", "https://web.example.com", us},
		{"another's", "eu", "https://eu.app.example.com", us},
		{"another's, over http", "eu", "http://eu.app.example.com", Deployment{Domain: "example.com", BaseURL: "http://us.app.example.com", Region: "us"}},
		{"another's, under the base path", "eu", "https://eu.app.example.com/base", Deployment{Domain: "example.com", BaseURL: "https://us.app.example.com/base", BasePath: "/base", Region: "us"}},
		{"another's, on localhost", "eu", "", Deployment{Domain: "localhost", BaseURL: "http://localhost:3000", Region: "us"}},
	} {
		if got := tt.d.RegionAppURL(tt.region); got != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestOwnAppURL(t *testing.T) {
	for _, tt := range []struct {
		name, want string
		d          Deployment
	}{
		{"home, at the host with no region", "https://us.app.example.com", Deployment{Domain: "example.com", BaseURL: "https://app.example.com", Region: "us", Home: true}},
		{"at its port and base path", "https://eu.app.example.com:8443/base", Deployment{Domain: "Example.com", BaseURL: "https://EU.app.example.com:8443/base", BasePath: "/base", Region: "eu"}},
		{"over http", "http://eu.app.example.com", Deployment{Domain: "example.com", BaseURL: "http://web.example.com", Region: "eu"}},
		{"no regions", "https://web.example.com", Deployment{Domain: "example.com", BaseURL: "https://web.example.com"}},
		{"a region on localhost", "http://localhost:3000", Deployment{Domain: "localhost", BaseURL: "http://localhost:3000", Region: "us"}},
	} {
		if got := tt.d.OwnAppURL(); got != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestOwnHosts(t *testing.T) {
	for _, tt := range []struct {
		d    Deployment
		want []string
	}{
		{Deployment{Domain: "Example.com"}, []string{"app.example.com", "mcp.example.com"}},
		{Deployment{Domain: "example.com", Region: "eu"}, []string{"eu.app.example.com", "eu.mcp.example.com"}},
		{Deployment{Domain: "example.com", Region: "us", Home: true}, []string{"us.app.example.com", "app.example.com", "us.mcp.example.com", "mcp.example.com"}},
		{Deployment{Domain: "localhost"}, nil},
	} {
		if got := tt.d.OwnHosts(); !slices.Equal(got, tt.want) {
			t.Errorf("%+v: OwnHosts = %q, want %q", tt.d, got, tt.want)
		}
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
		{Deployment{Domain: "example.com", BaseURL: "https://us.app.example.com", Secure: true, Region: "us", Home: true}, "https://us.app.example.com", "https://us.mcp.example.com/mcp", "https://us.mcp.example.com/mcp/workspace", "us.mcp.example.com mcp.example.com"},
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
		if got := strings.Join(tt.d.CoreMCPHosts(), " "); got != tt.host {
			t.Errorf("%+v: CoreMCPHosts = %q, want %q", tt.d, got, tt.host)
		}
	}
}

func TestCertificateNames(t *testing.T) {
	d := Deployment{Domain: "Example.com"}
	if got, want := d.CertNames(), []string{"app.example.com", "mcp.example.com"}; !slices.Equal(got, want) {
		t.Errorf("CertNames = %q, want %q", got, want)
	}
	for host, want := range map[string]bool{
		"APP.example.com":           true,
		"mcp.example.com":           true,
		"1.mcp.example.com":         false,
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

func TestCertificateNamesInARegion(t *testing.T) {
	for _, tt := range []struct {
		home    bool
		want    []string
		covered map[string]bool
	}{
		{false, []string{"us.app.example.com", "us.mcp.example.com"}, map[string]bool{
			"us.app.example.com": true, "US.mcp.example.com": true, "app.example.com": false, "mcp.example.com": false, "eu.app.example.com": false, "1.us.mcp.example.com": false,
		}},
		{true, []string{"us.app.example.com", "app.example.com", "us.mcp.example.com", "mcp.example.com"}, map[string]bool{
			"us.app.example.com": true, "us.mcp.example.com": true, "app.example.com": true, "mcp.example.com": true, "eu.app.example.com": false,
		}},
	} {
		d := Deployment{Domain: "example.com", Region: "us", Home: tt.home}
		if got := d.CertNames(); !slices.Equal(got, tt.want) {
			t.Errorf("home %v: CertNames = %q, want %q", tt.home, got, tt.want)
		}
		for host, want := range tt.covered {
			if got := d.CertCovers(host); got != want {
				t.Errorf("home %v: CertCovers(%q) = %v", tt.home, host, got)
			}
		}
	}
}

// What a request's host looks like, whatever the configured domain.
func TestRequestHost(t *testing.T) {
	for _, tt := range []struct {
		host   string
		mcp    bool
		origin string
	}{
		{"app.example.com", false, "http://app.example.com"},
		{"localhost:3000", false, "http://localhost:3000"},
		{"mcp.example.com", true, "https://mcp.example.com"},
		{"us.mcp.example.com:443", true, "https://us.mcp.example.com:443"},
		{"MCP.Example.com", true, "https://MCP.Example.com"},
		{"mcp.localhost:3000", true, "https://mcp.localhost:3000"},
		// A label that only ends in mcp is no MCP host.
		{"app.notmcp.example.com", false, "http://app.notmcp.example.com"},
		{"notmcp.example.com", false, "http://notmcp.example.com"},
		{"x-mcp.ngrok-free.app", false, "http://x-mcp.ngrok-free.app"},
		{"us.app.notmcp.example.com", false, "http://us.app.notmcp.example.com"},
		{"mcp", false, "http://mcp"},
		{"mcp:3000", false, "http://mcp:3000"},
		{"app.mcp:3000", false, "http://app.mcp:3000"},
	} {
		if got := IsMCP(tt.host); got != tt.mcp {
			t.Errorf("IsMCP(%q) = %v", tt.host, got)
		}
		if got := Origin(tt.host, false); got != tt.origin {
			t.Errorf("Origin(%q) = %q, want %q", tt.host, got, tt.origin)
		}
		if got, want := Origin(tt.host, true), "https://"+tt.host; got != want {
			t.Errorf("Origin(%q) over https = %q, want %q", tt.host, got, want)
		}
	}
}

func TestReturnURL(t *testing.T) {
	const base, path = "https://us.app.example.com/abc", "/mcp/oauth2/authorize?a=b"
	for _, tt := range []struct{ origin, base, host, want string }{
		{"http://US.app.example.com", base, "US.app.example.com", base + path},
		{"https://mcp.example.com", base, "mcp.example.com", "https://mcp.example.com" + path},
		{"http://localhost:3000", "http://localhost:3000", "localhost:3000", "http://localhost:3000" + path},
		{"http://localhost:5173", "http://localhost:3000", "localhost:5173", "http://localhost:5173" + path},
		{"https://h", "%zz", "h", "https://h" + path},
	} {
		if got := ReturnURL(tt.origin, tt.base, tt.host, path); got != tt.want {
			t.Errorf("ReturnURL(%q, %q) = %q, want %q", tt.origin, tt.base, got, tt.want)
		}
	}
}

func TestOtherRegions(t *testing.T) {
	regions := []string{"us", "eu", "ap"}
	for _, tt := range []struct {
		name string
		c    Config
		want map[string]string // each one's CoreMCP URL
	}{
		{"home", Config{Deployment: Deployment{Domain: "example.com", Secure: true, Region: "us", Home: true}, Regions: regions},
			map[string]string{"eu": "https://eu.mcp.example.com/mcp", "ap": "https://ap.mcp.example.com/mcp"}},
		{"not home", Config{Deployment: Deployment{Domain: "example.com", BaseURL: "https://x.org", Region: "eu"}, Regions: regions},
			map[string]string{"us": "https://us.mcp.example.com/mcp", "ap": "https://ap.mcp.example.com/mcp", "": "https://mcp.example.com/mcp"}},
		{"no list yet, over http", Config{Deployment: Deployment{Domain: "example.com", Region: "eu"}}, map[string]string{"": "http://mcp.example.com/mcp"}},
		{"no region", Config{Deployment: Deployment{Domain: "example.com"}, Regions: regions}, nil},
		{"a local domain", Config{Deployment: Deployment{Domain: "localhost", Region: "eu"}, Regions: regions}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.c.OtherRegions()
			if len(got) != len(tt.want) {
				t.Errorf("got %d regions, want %d", len(got), len(tt.want))
			}
			for id, core := range tt.want {
				app := strings.TrimSuffix(strings.Replace(core, "mcp.", "app.", 1), "/mcp")
				if d := got[id]; d.CoreMCPURL() != core || d.AppURL() != app {
					t.Errorf("%q is at %q and %q, want %q and %q", id, d.CoreMCPURL(), d.AppURL(), core, app)
				}
			}
		})
	}
}

func TestSignInOrigin(t *testing.T) {
	home := Deployment{Domain: "example.com", BaseURL: "https://us.app.example.com", Region: "us", Home: true}
	homeAtBare := Deployment{Domain: "example.com", BaseURL: "https://app.example.com", Region: "us", Home: true}
	ported := Deployment{Domain: "example.com", BaseURL: "https://us.app.example.com:8443/agentrq", BasePath: "/agentrq", Region: "us", Home: true}
	for _, tt := range []struct {
		name string
		d    Deployment
		host string
		want string
	}{
		{"home: the address with no region", home, "App.Example.com", "https://app.example.com"},
		{"home: its own", home, "us.app.example.com", "https://us.app.example.com"},
		{"home at the bare address: its own", homeAtBare, "us.app.example.com", "https://us.app.example.com"},
		{"home: at BaseURL's port", ported, "app.example.com:8443", "https://app.example.com:8443"},
		{"home: at another port", ported, "app.example.com", ""},
		{"home: another region's", home, "eu.app.example.com", ""},
		{"home: the MCP host", home, "mcp.example.com", ""},
		{"home: anyone's", home, "app.example.com.evil.test", ""},
		{"another region", Deployment{Domain: "example.com", BaseURL: "https://eu.app.example.com", Region: "eu"}, "eu.app.example.com", ""},
		{"no regions", Deployment{Domain: "example.com", BaseURL: "https://app.example.com"}, "app.example.com", ""},
		{"no regions, home set", Deployment{Domain: "example.com", BaseURL: "https://app.example.com", Home: true}, "app.example.com", ""},
	} {
		if got := tt.d.SignInOrigin(tt.host); got != tt.want {
			t.Errorf("%s: SignInOrigin(%q) = %q, want %q", tt.name, tt.host, got, tt.want)
		}
	}
}

func TestSignInURLs(t *testing.T) {
	for _, tt := range []struct {
		name string
		d    Deployment
		want []string
	}{
		{"home", Deployment{Domain: "example.com", BaseURL: "https://us.app.example.com/agentrq", BasePath: "/agentrq", Region: "us", Home: true},
			[]string{"https://us.app.example.com/agentrq", "https://app.example.com/agentrq"}},
		{"home at the address with no region", Deployment{Domain: "example.com", BaseURL: "https://app.example.com", Region: "us", Home: true},
			[]string{"https://app.example.com", "https://us.app.example.com"}},
		{"another region", Deployment{Domain: "example.com", BaseURL: "https://eu.app.example.com", Region: "eu"}, []string{"https://eu.app.example.com"}},
		{"no regions", Deployment{Domain: "example.com", BaseURL: "https://app.example.com"}, []string{"https://app.example.com"}},
		{"no regions, home set", Deployment{Domain: "example.com", BaseURL: "https://agentrq.example.org", Home: true}, []string{"https://agentrq.example.org"}},
		{"another region at an address of its own", Deployment{Domain: "example.com", BaseURL: "https://agentrq.example.eu", Region: "eu"}, []string{"https://agentrq.example.eu"}},
	} {
		if got := tt.d.SignInURLs(); !slices.Equal(got, tt.want) {
			t.Errorf("%s: SignInURLs() = %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestMuxedMatchesAHostAsServeMuxDoes(t *testing.T) {
	names := []string{"mcp.example.com"}
	for host, want := range map[string]bool{"mcp.example.com": true, "mcp.example.com:8443": true, "MCP.example.com": false, "mcp.example.com.": false, "app.example.com": false, "": false} {
		if got := Muxed(host, names); got != want {
			t.Errorf("Muxed(%q) = %v, want %v", host, got, want)
		}
	}
}
