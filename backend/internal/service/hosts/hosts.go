// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package hosts

import (
	"fmt"
	"net/url"
	"slices"
	"strconv"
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
	// WorkspaceMCP is the MCP host of the workspace in Match.WorkspaceID.
	WorkspaceMCP
	// BadWorkspaceMCP is a workspace's MCP host whose id, Match.Label, does
	// not parse.
	BadWorkspaceMCP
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
		Kind        Kind
		Host        string
		Label       string
		WorkspaceID int64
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

// New refuses an allowed host that is not a host name, and a BaseURL at
// another region's host.
func New(cfg Config) (Service, error) {
	allowed, err := newHostMatcher(cfg.AllowedHosts)
	if err != nil {
		return nil, err
	}
	s := &service{
		Deployment:  cfg.Deployment,
		domain:      strings.ToLower(cfg.Domain),
		proxyDomain: strings.ToLower(cfg.ProxyDomain),
		app:         cfg.hostsOf("app"),
		mcp:         cfg.hostsOf("mcp"),
		others:      cfg.others(),
		allowed:     allowed,
	}
	if u, err := url.Parse(cfg.BaseURL); err == nil && s.Classify(u.Host).Kind == OtherRegion {
		return nil, fmt.Errorf("app.baseUrl: %q %w", cfg.BaseURL, ErrBaseURLRegion)
	}
	return s, nil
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
		d := Deployment{Domain: c.Domain, Secure: c.scheme() == "https://", Region: id}
		d.BaseURL = d.scheme() + d.host("app")
		others[id] = d
	}
	return others
}

func (s *service) Classify(host string) Match {
	m := Match{Host: Name(host)}
	mcp, isWorkspace := s.workspaceOf(m.Host)
	switch {
	case s.domain == "" || isLoopback(m.Host) || isTunnel(m.Host):
		m.Kind = Unchecked
	case m.Host == s.domain || s.proxyDomain != "" && m.Host == s.proxyDomain:
		m.Kind = Domain
	// Before this server's own: in the home region eu.mcp.{domain} also looks
	// like a workspace's host.
	case s.inOtherRegion(&m):
	case slices.Contains(s.mcp, m.Host):
		m.Kind = CoreMCP
	case isWorkspace:
		m.Label = strings.TrimSuffix(m.Host, "."+mcp)
		m.Kind = BadWorkspaceMCP
		if id, ok := parseWorkspaceLabel(m.Label); ok {
			m.Kind, m.WorkspaceID = WorkspaceMCP, id
		}
	case slices.Contains(s.app, m.Host):
		m.Kind = App
	case s.isHomeRegions(&m):
	// Last, so a wildcard over the domain never takes an MCP host from its
	// routing.
	case s.allowed.match(m.Host):
		m.Kind = Allowed
	}
	return m
}

// workspaceOf is the MCP host that host, a workspace's, is under.
func (s *service) workspaceOf(host string) (string, bool) {
	for _, mcp := range s.mcp {
		if strings.HasSuffix(host, "."+mcp) {
			return mcp, true
		}
	}
	return "", false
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
	case m.Host == mcp || strings.HasSuffix(m.Host, "."+mcp):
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

func parseWorkspaceLabel(label string) (int64, bool) {
	id, err := strconv.ParseInt(label, 36, 64)
	return id, err == nil
}
