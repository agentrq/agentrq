// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"fmt"
	"strings"

	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/config"
	"github.com/agentrq/agentrq/backend/internal/service/hosts"
	"github.com/agentrq/agentrq/backend/internal/service/license"
	"github.com/agentrq/agentrq/backend/internal/service/region"
)

// defaultBaseURL is app.baseUrl in base.yaml, which a server stores when it
// was given none.
const defaultBaseURL = "http://localhost:3000"

// newDeployment is where the server is served, which everything that names a
// host or builds a URL is given. In a region, app.baseUrl left as it comes is
// the region's own address.
func newDeployment(cfg Config) hosts.Deployment {
	d := hosts.Deployment{Domain: cfg.App.Domain, BaseURL: strings.TrimSuffix(cfg.App.BaseURL, "/"), BasePath: normalBasePath(cfg.App.BasePath), Secure: effectiveCookieSecure(cfg), MCPHost: strings.ToLower(cfg.MCP.Host)}
	// Also before the list of regions is saved: the admin enters it in the web
	// app, at the region's own address.
	if cfg.Regions.Current != "" {
		d.Region, d.Home = cfg.Regions.Current, cfg.Regions.Home
	}
	if url := d.DefaultAppURL(); url != "" && (d.BaseURL == "" || d.BaseURL == defaultBaseURL) {
		d.BaseURL = url
	}
	if d.BaseURL == "" {
		d.BaseURL = fmt.Sprintf("http://localhost:%d", cfg.App.Port)
	}
	return d
}

// signUpRegion is the region an account is made in only for who chose it, ""
// for none. None until the list of regions is saved: the sign-up page offers
// a region only from the list, so before it nobody could choose this one.
func signUpRegion(regions region.Config) string {
	if !regions.Enabled() {
		return ""
	}
	return regions.Current
}

// normalBasePath is app.basePath with a leading slash and no trailing one, or
// empty. One that reads as another host's address is dropped.
func normalBasePath(p string) string {
	p = strings.TrimSuffix(p, "/")
	if p != "" && !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	if strings.HasPrefix(p, "//") || strings.HasPrefix(p, "/\\") {
		return ""
	}
	return p
}

// hostsConfig is d with the other hosts the server is reached at, and the
// regions whose hosts it refuses.
func hostsConfig(cfg Config, d hosts.Deployment) hosts.Config {
	c := hosts.Config{Deployment: d, ProxyDomain: cfg.App.ProxyDomain, AllowedHosts: cfg.App.AllowedHosts}
	for _, r := range cfg.Regions.List {
		c.Regions = append(c.Regions, r.ID)
	}
	return c
}

// tokenRegion is the region the server at c mints tokens for, and where those
// of the other regions are to be used.
func tokenRegion(c hosts.Config) auth.Region {
	r := auth.Region{ID: c.Region, Home: c.Home, Others: map[string]auth.RegionURLs{}}
	for id, d := range c.OtherRegions() {
		r.Others[id] = auth.RegionURLs{App: d.AppURL(), CoreMCP: d.CoreMCPURL(), WorkspaceMCP: d.WorkspaceMCPURL()}
	}
	return r
}

// newLicense is the license of the server at d.
func newLicense(cfg Config, d hosts.Deployment) license.Service {
	return license.New(cfg.License, licenseNames(d), nil)
}

// licenseNames are the names a key may give the server at d: its web app's
// host and the domain, so that one key covers the reverse proxy and every
// server behind it. With no region the domain counts only while the web app is
// in it. In a region its hosts count too: a key from before the regions, for
// the app's host with none, still holds in the home region. The server checks
// its own key against them, and gives add-ons the same list
// (addon.Host.LicenseNames) to check theirs.
func licenseNames(d hosts.Deployment) []string {
	if d.Region == "" {
		if d.AppInDomain() {
			return license.Names(d.AppURL(), d.Domain)
		}
		return license.Names(d.AppURL())
	}
	return license.Names(d.AppURL(), append(d.OwnHosts(), d.Domain)...)
}

// appURL is the web app's address under c, a config that loads.
func appURL(c config.Service) string {
	cfg, _ := LoadConfig(c)
	return newDeployment(cfg).AppURL()
}

// signInURLs are the web app's addresses a sign-in finishes at under c, as
// stored.
func signInURLs(c config.Service) []string {
	cfg, _ := LoadConfig(c)
	return newDeployment(cfg).SignInURLs()
}

// regionBaseURL is the address app.baseUrl left at its default takes under
// c, a config that loads: the region's own, in a region; none without
// regions, where the default is what it says. inUse is whether app.baseUrl
// is left so.
func regionBaseURL(c config.Service) (url string, inUse bool) {
	cfg, _ := LoadConfig(c)
	set := strings.TrimSuffix(cfg.App.BaseURL, "/")
	cfg.App.BaseURL = ""
	return newDeployment(cfg).DefaultAppURL(), set == "" || set == defaultBaseURL
}
