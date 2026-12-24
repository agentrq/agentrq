// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/service/hosts"
	"github.com/agentrq/agentrq/backend/internal/service/region"
)

func regionConfig(own string, home bool) region.Config {
	return region.Config{Current: own, Home: home, List: []region.Region{{ID: "us", Name: "United States"}, {ID: "eu", Name: "Europe"}}}
}

func TestNewDeployment(t *testing.T) {
	for _, tt := range []struct {
		name          string
		base          string
		domain        string
		regions       region.Config
		want          string
		wantRegion    string
		wantHomeNames bool
	}{
		{"no regions", "https://app.example.com/", "example.com", region.Config{}, "https://app.example.com", "", false},
		{"region, its list not saved yet", defaultBaseURL, "example.com", region.Config{Current: "eu"}, "https://eu.app.example.com", "eu", false},
		{"no regions, the default", defaultBaseURL, "example.com", region.Config{}, defaultBaseURL, "", false},
		{"nothing set", "", "localhost", region.Config{}, "http://localhost:4000", "", false},
		{"region, the default", defaultBaseURL, "example.com", regionConfig("eu", false), "https://eu.app.example.com", "eu", false},
		{"region, nothing set", "", "example.com", regionConfig("us", true), "https://us.app.example.com", "us", true},
		{"region, its own address set", "https://agentrq.example.org", "example.com", regionConfig("eu", false), "https://agentrq.example.org", "eu", false},
		{"region on a local domain", "", "localhost", regionConfig("eu", false), "http://localhost:4000", "eu", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := Config{Regions: tt.regions}
			cfg.App.BaseURL, cfg.App.Domain, cfg.App.Port, cfg.App.CookieSecure = tt.base, tt.domain, 4000, "true"
			want := hosts.Deployment{Domain: tt.domain, BaseURL: tt.want, Secure: true, Region: tt.wantRegion, Home: tt.wantHomeNames}
			if got := newDeployment(cfg); got != want {
				t.Errorf("newDeployment = %+v, want %+v", got, want)
			}
		})
	}
}

// The names add-ons check a key against are the very names the server checks
// its own against, with or without regions.
func TestLicenseNames(t *testing.T) {
	regions := func(own string, home bool) region.Config {
		return region.Config{Current: own, Home: home, List: []region.Region{{ID: "us", Name: "Home"}, {ID: "west", Name: "West"}}}
	}
	for _, tt := range []struct {
		name    string
		base    string
		regions region.Config
		want    []string
	}{
		{"no regions, the app under the domain", "https://app.example.com/", region.Config{}, []string{"app.example.com", "example.com"}},
		{"no regions, the app at the domain", "https://EXAMPLE.com:8443", region.Config{}, []string{"example.com"}},
		{"no regions, the app at a host only ending like the domain", "https://notexample.com", region.Config{}, []string{"notexample.com"}},
		{"no regions, a BaseURL of its own", "https://Agents.Example.org:8443/x", region.Config{}, []string{"agents.example.org"}},
		{"the home region", defaultBaseURL, regions("us", true), []string{"us.app.example.com", "app.example.com", "us.mcp.example.com", "mcp.example.com", "example.com"}},
		{"a region that is not home", defaultBaseURL, regions("west", false), []string{"west.app.example.com", "west.mcp.example.com", "example.com"}},
		{"a region with a BaseURL of its own", "https://agents.example.org", regions("west", false), []string{"agents.example.org", "west.app.example.com", "west.mcp.example.com", "example.com"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := Config{Regions: tt.regions, ConfigSvc: bundledConfig(t)}
			cfg.App.BaseURL, cfg.App.Domain, cfg.App.CookieSecure = tt.base, "Example.com", "true"
			d := newDeployment(cfg)
			cfg.LicenseSvc = newLicense(cfg, d)
			if got := cfg.LicenseSvc.Names(context.Background()); !slices.Equal(got, tt.want) {
				t.Errorf("the server checks %q, want %q", got, tt.want)
			}
			h, err := (&addOnServices{cfg: cfg, deployment: d, storageDir: t.TempDir()}).host(addon.AddOn{Name: "probe"})
			if err != nil || !slices.Equal(h.LicenseNames, tt.want) {
				t.Errorf("add-ons check %q (%v), want %q", h.LicenseNames, err, tt.want)
			}
		})
	}
}

// With no region, one key names the domain for the proxy and the server both,
// one naming the app's host still holds, and any other locks the server.
func TestLicenseServerNameWithNoRegion(t *testing.T) {
	const app, elsewhere = "https://app.us.example.com", "https://agents.example.org"
	for _, tt := range []struct {
		name, base, domain, serverName string
		want                           bool
	}{
		{"the domain", app, "us.example.com", "us.example.com", true},
		{"the app's host", app, "us.example.com", "app.us.example.com", true},
		{"another host in the domain", app, "us.example.com", "other.us.example.com", false},
		{"the domain above", app, "us.example.com", "example.com", false},
		{"the domain, the web app outside it", elsewhere, "us.example.com", "us.example.com", false},
		{"the app's host, outside the domain", elsewhere, "us.example.com", "agents.example.org", true},
		{"no name, with no domain", app, "", "", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var cfg Config
			cfg.App.BaseURL, cfg.App.Domain = tt.base, tt.domain
			if got := slices.Contains(licenseNames(newDeployment(cfg)), tt.serverName); got != tt.want {
				t.Errorf("a key naming %q holds = %v, want %v", tt.serverName, got, tt.want)
			}
		})
	}
}

// Every part of a whole server in a region takes it from the one deployment.
func TestAServerInARegion(t *testing.T) {
	a := newTestApp(t, func(c *Config) {
		c.App.Domain, c.App.BaseURL, c.App.CookieSecure = "example.com", "", "true"
		c.Regions = regionConfig("us", true)
	})
	get := func(url string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, url, nil)
		// As an MCP client asks: a browser gets the setup page instead.
		req.Header.Set("Accept", "application/json, text/event-stream")
		a.server.(http.Handler).ServeHTTP(rec, req)
		return rec
	}
	for _, host := range []string{"us.mcp.example.com", "mcp.example.com"} {
		if body := get("https://" + host + "/.well-known/oauth-protected-resource/mcp").Body.String(); !strings.Contains(body, `"resource":"https://`+host+`/mcp"`) {
			t.Errorf("%s: protected resource = %s", host, body)
		}
		rec := httptest.NewRecorder()
		a.server.(http.Handler).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "https://"+host+"/", strings.NewReader("{}")))
		if want := `resource_metadata="https://` + host + `/.well-known/oauth-protected-resource/mcp"`; rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Header().Get("WWW-Authenticate"), want) {
			t.Errorf("%s: POST / = %d %q, want CoreMCP's challenge", host, rec.Code, rec.Header().Get("WWW-Authenticate"))
		}
	}
	for _, host := range []string{"us.mcp.example.com", "mcp.example.com"} {
		want := `resource_metadata="https://` + host + `/.well-known/oauth-protected-resource/mcp/workspace"`
		if rec := get("https://" + host + "/mcp/workspace"); rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Header().Get("WWW-Authenticate"), want) {
			t.Errorf("%s: /mcp/workspace = %d %q", host, rec.Code, rec.Header().Get("WWW-Authenticate"))
		}
		// Native ACP's own refusal, not CoreMCP's JSON-RPC one.
		if rec := get("https://" + host + acpV1Path); rec.Code != http.StatusUnauthorized || strings.Contains(rec.Body.String(), "jsonrpc") {
			t.Errorf("%s: native ACP = %d %q", host, rec.Code, rec.Body.String())
		}
		if body := get("https://" + host + "/.well-known/oauth-protected-resource/mcp/workspace").Body.String(); !strings.Contains(body, `"resource":"https://`+host+`/mcp/workspace"`) {
			t.Errorf("%s: the static URL's protected resource = %s", host, body)
		}
	}
	if rec := get("https://eu.app.example.com/"); rec.Code != http.StatusMisdirectedRequest {
		t.Errorf("another region's host = %d", rec.Code)
	}
	if body := get("https://us.app.example.com/api/v1/auth/config").Body.String(); !strings.Contains(body, `"allowedRedirectDomains":["us.app.example.com","app.example.com","us.mcp.example.com","mcp.example.com"]`) {
		t.Errorf("auth config = %s", body)
	}
	const request = "/oauth2/authorize?redirect_uri=http%3A%2F%2Flocalhost%2Fcb&code_challenge=E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM&code_challenge_method=S256"
	onApp := get("https://us.mcp.example.com" + request).Header().Get("Location")
	if onApp != "https://us.app.example.com/mcp"+request {
		t.Fatalf("authorize goes on at %q", onApp)
	}
	if login := get(onApp).Header().Get("Location"); !strings.HasPrefix(login, "https://us.app.example.com/login?redirect_url=https%3A%2F%2Fus.app.example.com%2Fmcp%2Foauth2%2Fauthorize") {
		t.Errorf("the login is at %q", login)
	}
	onApp = get("https://us.mcp.example.com/mcp/workspace" + request).Header().Get("Location")
	if onApp != "https://us.app.example.com/mcp/workspace"+request {
		t.Fatalf("the static URL's authorize goes on at %q", onApp)
	}
	if login := get(onApp).Header().Get("Location"); !strings.HasPrefix(login, "https://us.app.example.com/login?redirect_url=https%3A%2F%2Fus.app.example.com%2Fmcp%2Fworkspace%2Foauth2%2Fauthorize") {
		t.Errorf("the static URL's login is at %q", login)
	}
}

func TestCheckConfigRefusesAnotherRegionsBaseURL(t *testing.T) {
	cfg := Config{Regions: regionConfig("eu", false)}
	cfg.App.BaseURL, cfg.App.Domain = "https://app.example.com", "example.com"
	if _, err := hosts.New(hostsConfig(cfg, newDeployment(cfg))); !errors.Is(err, hosts.ErrBaseURLRegion) {
		t.Fatalf("err = %v", err)
	}
}

func TestTokenRegion(t *testing.T) {
	for _, home := range []bool{true, false} {
		r := tokenRegion(hosts.Config{Deployment: hosts.Deployment{Domain: "example.com", Secure: true, Region: "us", Home: home}, Regions: []string{"us", "eu"}})
		if r.ID != "us" || r.Home != home || r.Others["eu"].App != "https://eu.app.example.com" {
			t.Errorf("home %v: got %+v", home, r)
		}
	}
}

// The login page and a refused token send a person to the same address of
// another region, base path and all.
func TestARefusedTokenAndTheLoginPageNameOneAddress(t *testing.T) {
	for _, base := range []string{"", "agentrq/", "/agentrq"} {
		cfg := Config{Regions: regionConfig("eu", false)}
		cfg.App.Domain, cfg.App.BasePath, cfg.App.CookieSecure = "example.com", base, "true"
		d := newDeployment(cfg)
		want := "https://us.app.example.com" + normalBasePath(base)
		if got, page := tokenRegion(hostsConfig(cfg, d)).Others["us"].App, d.RegionAppURL("us"); got != want || page != want {
			t.Errorf("base %q: token names %q, login page %q, want %q", base, got, page, want)
		}
		if got := d.AppURL(); got != "https://eu.app.example.com"+normalBasePath(base) {
			t.Errorf("base %q: own address %q", base, got)
		}
	}
	for in, want := range map[string]string{"": "", "/": "", "a/b/": "/a/b", "//evil.example": "", "/\\evil": ""} {
		if got := normalBasePath(in); got != want {
			t.Errorf("normalBasePath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSignUpRegion(t *testing.T) {
	for _, tt := range []struct {
		name    string
		regions region.Config
		want    string
	}{
		{"none", region.Config{}, ""},
		{"a region with no list yet", region.Config{Current: "us"}, ""},
		{"a region in the list", regionConfig("us", true), "us"},
	} {
		if got := signUpRegion(tt.regions); got != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
}
