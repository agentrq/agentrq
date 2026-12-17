// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"fmt"
	"strings"

	"github.com/agentrq/agentrq/backend/internal/service/config"
	"github.com/agentrq/agentrq/backend/internal/service/hosts"
	"github.com/agentrq/agentrq/backend/internal/service/license"
)

// defaultBaseURL is app.baseUrl in base.yaml, which a server stores when it
// was given none.
const defaultBaseURL = "http://localhost:3000"

// newDeployment is where the server is served, which everything that names a
// host or builds a URL is given. In a region, app.baseUrl left as it comes is
// the region's own address.
func newDeployment(cfg Config) hosts.Deployment {
	d := hosts.Deployment{Domain: cfg.App.Domain, BaseURL: strings.TrimSuffix(cfg.App.BaseURL, "/"), Secure: effectiveCookieSecure(cfg)}
	if cfg.Regions.Enabled() {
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

// hostsConfig is d with the other hosts the server is reached at, and the
// regions whose hosts it refuses.
func hostsConfig(cfg Config, d hosts.Deployment) hosts.Config {
	c := hosts.Config{Deployment: d, ProxyDomain: cfg.App.ProxyDomain, AllowedHosts: cfg.App.AllowedHosts}
	for _, r := range cfg.Regions.List {
		c.Regions = append(c.Regions, r.ID)
	}
	return c
}

// newLicense is the license of the server at d. In a region its key may name
// the domain instead of the region's host.
func newLicense(cfg Config, d hosts.Deployment) license.Service {
	var domain string
	if d.Region != "" {
		domain = d.Domain
	}
	return license.New(cfg.License, d.AppURL(), domain, nil)
}

// appURL is the web app's address under c, a config that loads.
func appURL(c config.Service) string {
	cfg, _ := LoadConfig(c)
	return newDeployment(cfg).AppURL()
}
