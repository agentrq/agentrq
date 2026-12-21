// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package hosts

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
)

// Kind is what a request's host is to this server.
type Kind int

const (
	// NotOurs is a host this server does not answer for.
	NotOurs Kind = iota
	// Unchecked is a loopback or tunnel host, or any host when no domain is
	// set: served as it is, for local development.
	Unchecked
	// Domain is the bare domain, or the reverse proxy's.
	Domain
	// App is the web app's host.
	App
	// CoreMCP is the account-wide MCP server's host.
	CoreMCP
	// GoneMCP is under the MCP host, where each workspace had a host of its
	// own.
	GoneMCP
	// Allowed is one of app.allowedHosts.
	Allowed
	// OtherRegion is a host of another region's server.
	OtherRegion
)

type (
	// Config is the deployment, and the other hosts it is reached at.
	Config struct {
		Deployment
		ProxyDomain string
		// AllowedHosts are other hosts the web app is served at, like the
		// domain; *.example.com allows each subdomain.
		AllowedHosts []string
		// Regions are the ids of every region, this one's included.
		Regions []string
	}

	// Match is what Classify found. Host is lowercase and has no port.
	Match struct {
		Kind Kind
		Host string
		// For OtherRegion: whose host it is, empty for the home region's,
		// and this server's host for the same service.
		Region  string
		OwnHost string
	}

	Service interface {
		// Classify says what a request's host, with or without a port, is.
		Classify(host string) Match
		AppURL() string
		CoreMCPURL() string
		WorkspaceMCPURL() string
		CoreMCPHosts() []string
		CertNames() []string
		CertCovers(host string) bool
	}

	service struct {
		Deployment
		domain, proxyDomain string
		app, mcp            []string
		others              []string // the other regions' ids
		allowed             hostMatcher
	}
)

// New refuses an allowed host that is not a host name, a BaseURL at another
// region's host, and an MCPHost checkMCPHost refuses.
func New(cfg Config) (Service, error) {
	allowed, err := newHostMatcher(cfg.AllowedHosts)
	if err != nil {
		return nil, err
	}
	if err := cfg.checkMCPHost(); err != nil {
		return nil, err
	}
	s := &service{
		Deployment:  cfg.Deployment,
		domain:      strings.ToLower(cfg.Domain),
		proxyDomain: strings.ToLower(cfg.ProxyDomain),
		app:         cfg.appHosts(),
		mcp:         cfg.mcpHosts(),
		others:      cfg.others(),
		allowed:     allowed,
	}
	if u, err := url.Parse(cfg.BaseURL); err == nil && s.Classify(u.Host).Kind == OtherRegion {
		return nil, fmt.Errorf("app.baseUrl: %q %w", cfg.BaseURL, ErrBaseURLRegion)
	}
	return s, nil
}

// checkMCPHost refuses an MCPHost that is not a bare host name, one set in a
// region, one sharing a web app served under a base path, and a host of its
// own on a domain no cookie can name, or while it or the web app's is outside
// the domain.
func (d Deployment) checkMCPHost() error {
	if d.MCPHost == "" {
		return nil
	}
	if u, err := url.Parse("https://" + d.MCPHost); err != nil || u.Host != d.MCPHost || strings.ContainsAny(d.MCPHost, "*:") {
		return fmt.Errorf("mcp.host: %q %w", d.MCPHost, ErrMCPHostName)
	}
	if d.Region != "" {
		return fmt.Errorf("mcp.host: %q with region %q %w", d.MCPHost, d.Region, ErrMCPHostRegion)
	}
	if d.MCPHost == d.baseHost() {
		if p := d.basePathOf(); p != "" {
			return fmt.Errorf("mcp.host: %q with app.basePath %q %w", d.MCPHost, p, ErrMCPHostBasePath)
		}
		return nil
	}
	if !d.cookieDomain() {
		return fmt.Errorf("mcp.host: %q with app.domain %q %w", d.MCPHost, d.Domain, ErrMCPHostNoCookieDomain)
	}
	if !d.inDomain(d.MCPHost) || !d.inDomain(d.baseHost()) {
		return fmt.Errorf("mcp.host: %q and app.baseUrl %q %w %q", d.MCPHost, d.BaseURL, ErrMCPHostOutsideDomain, d.Domain)
	}
	return nil
}

// inDomain reports whether host is the domain or under it.
func (d Deployment) inDomain(host string) bool {
	domain := strings.ToLower(d.Domain)
	return domain != "" && (host == domain || strings.HasSuffix(host, "."+domain))
}

// others are the ids of the other regions; none on a server in no region.
func (c Config) others() []string {
	if c.Region == "" {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(c.Regions), func(id string) bool { return id == c.Region })
}

// OtherRegions are the deployments of the other regions by id, with the home
// region's, at the domain's own names, also at "" unless this is it. None on a
// local domain, where a region has no host of its own.
func (c Config) OtherRegions() map[string]Deployment {
	if c.Region == "" || !c.hasMCPHosts() {
		return nil
	}
	ids := c.others()
	if !c.Home {
		ids = append(ids, "")
	}
	others := make(map[string]Deployment, len(ids))
	for _, id := range ids {
		d := Deployment{Domain: c.Domain, Secure: c.scheme() == "https://", Region: id, BasePath: c.BasePath}
		d.BaseURL = d.appHostURL()
		others[id] = d
	}
	return others
}

func (s *service) Classify(host string) Match {
	m := Match{Host: Name(host)}
	switch {
	case s.domain == "" || isLoopback(m.Host) || isTunnel(m.Host):
		m.Kind = Unchecked
	case m.Host == s.domain || s.proxyDomain != "" && m.Host == s.proxyDomain:
		m.Kind = Domain
	case s.inOtherRegion(&m):
	case slices.Contains(s.mcp, m.Host):
		m.Kind = CoreMCP
	case slices.Contains(s.app, m.Host):
		m.Kind = App
	case s.isHomeRegions(&m):
	// Before the allowed hosts: under a wildcard its /mcp would be CoreMCP's.
	case s.MCPHost == "" && strings.HasSuffix(m.Host, ".mcp."+s.domain):
		m.Kind = GoneMCP
	// Last, so a wildcard over the domain never takes an MCP host from its
	// routing.
	case s.allowed.match(m.Host):
		m.Kind = Allowed
	}
	return m
}

// inOtherRegion fills m for a host that names another region.
func (s *service) inOtherRegion(m *Match) bool {
	for _, id := range s.others {
		if s.fillOther(m, id, id+".app."+s.domain, id+".mcp."+s.domain) {
			return true
		}
	}
	return false
}

// isHomeRegions fills m for a host with no region, on a server that is not
// the home region's.
func (s *service) isHomeRegions(m *Match) bool {
	return s.Region != "" && !s.Home && s.fillOther(m, "", "app."+s.domain, "mcp."+s.domain)
}

func (s *service) fillOther(m *Match, region, app, mcp string) bool {
	var own string
	switch {
	case m.Host == app:
		own = s.app[0]
	case m.Host == mcp:
		own = s.mcp[0]
	default:
		return false
	}
	m.Kind, m.Region, m.OwnHost = OtherRegion, region, own
	return true
}

// Name is a request's host in lower case and without its port.
func Name(host string) string {
	host, _, _ = strings.Cut(strings.ToLower(host), ":")
	return host
}

// isLoopback matches whole names: localhost.example.org is anybody's.
func isLoopback(host string) bool { return host == "localhost" || host == "127.0.0.1" }

func isTunnel(host string) bool {
	return strings.HasSuffix(host, ".ngrok-free.app") || strings.HasSuffix(host, ".ngrok.io")
}
