// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package hosts

import (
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
)

type (
	// Config is the deployment, and the other hosts it is reached at.
	Config struct {
		Deployment
		ProxyDomain string
		// AllowedHosts are other hosts the web app is served at, like the
		// domain; *.example.com allows each subdomain.
		AllowedHosts []string
	}

	// Match is what Classify found. Host is lowercase and has no port.
	Match struct {
		Kind        Kind
		Host        string
		Label       string
		WorkspaceID int64
	}

	Service interface {
		// Classify says what a request's host, with or without a port, is.
		Classify(host string) Match
		AppURL() string
		CoreMCPURL() string
		WorkspaceMCPURL(workspaceID int64) string
		CoreMCPHost() string
		CertNames() []string
		CertCovers(host string) bool
	}

	service struct {
		Deployment
		domain, proxyDomain string
		app, mcp            string
		allowed             hostMatcher
	}
)

// New refuses an allowed host that is not a host name.
func New(cfg Config) (Service, error) {
	allowed, err := newHostMatcher(cfg.AllowedHosts)
	if err != nil {
		return nil, err
	}
	return &service{
		Deployment:  cfg.Deployment,
		domain:      strings.ToLower(cfg.Domain),
		proxyDomain: strings.ToLower(cfg.ProxyDomain),
		app:         strings.ToLower(cfg.host("app")),
		mcp:         strings.ToLower(cfg.host("mcp")),
		allowed:     allowed,
	}, nil
}

func (s *service) Classify(host string) Match {
	m := Match{Host: Name(host)}
	switch {
	case s.domain == "" || isLoopback(m.Host) || isTunnel(m.Host):
		m.Kind = Unchecked
	case m.Host == s.domain || s.proxyDomain != "" && m.Host == s.proxyDomain:
		m.Kind = Domain
	case m.Host == s.mcp:
		m.Kind = CoreMCP
	case strings.HasSuffix(m.Host, "."+s.mcp):
		m.Label = strings.TrimSuffix(m.Host, "."+s.mcp)
		m.Kind = BadWorkspaceMCP
		if id, ok := parseWorkspaceLabel(m.Label); ok {
			m.Kind, m.WorkspaceID = WorkspaceMCP, id
		}
	case m.Host == s.app:
		m.Kind = App
	// Last, so a wildcard over the domain never takes an MCP host from its
	// routing.
	case s.allowed.match(m.Host):
		m.Kind = Allowed
	}
	return m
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
