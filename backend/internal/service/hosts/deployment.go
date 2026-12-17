// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package hosts is the one place that knows the host names this server is
// served at: what a request's host is, and the URLs and certificate names
// built from the domain.
package hosts

import (
	"slices"
	"strings"
)

// Deployment is where this server is served: its names and URLs.
type Deployment struct {
	Domain  string
	BaseURL string
	// Secure hands the MCP hosts out as https, as an https BaseURL does.
	Secure bool
	// Region comes before each host name, as in us.app.example.com. Empty,
	// the names are the domain's own.
	Region string
}

// host is the host of one service of the deployment, app or mcp.
func (d Deployment) host(service string) string {
	if d.Region != "" {
		service = d.Region + "." + service
	}
	return service + "." + d.Domain
}

// AppURL is the web app's.
func (d Deployment) AppURL() string { return d.BaseURL }

// CoreMCPURL is the account-wide MCP server's.
func (d Deployment) CoreMCPURL() string {
	if d.hasMCPHosts() {
		return d.scheme() + d.host("mcp") + "/mcp"
	}
	return d.BaseURL + "/mcp"
}

// WorkspaceMCPURL is the workspaces' MCP server's: one URL for all of them, as
// the token names the workspace.
func (d Deployment) WorkspaceMCPURL() string { return d.CoreMCPURL() + "/workspace" }

// CoreMCPHost is the host CoreMCP answers on at every path; none for a local
// domain, which serves it at /mcp only.
func (d Deployment) CoreMCPHost() string {
	if d.Domain == "" || d.Domain == "localhost" || d.Domain == "127.0.0.1" {
		return ""
	}
	return d.host("mcp")
}

// CertNames are the names the certificate covers: the app's and the MCP host.
func (d Deployment) CertNames() []string {
	return []string{strings.ToLower(d.host("app")), strings.ToLower(d.host("mcp"))}
}

// CertCovers reports whether host, without a port, is served over TLS here.
func (d Deployment) CertCovers(host string) bool {
	return slices.Contains(d.CertNames(), strings.ToLower(host))
}

// hasMCPHosts reports whether the MCP servers get a host of their own.
func (d Deployment) hasMCPHosts() bool {
	return d.Domain != "" && !strings.HasPrefix(d.Domain, "localhost") && !strings.HasPrefix(d.Domain, "127.0.0.1")
}

// scheme is the MCP hosts'. An https BaseURL counts as well as Secure, which is
// off when a proxy in front ends TLS.
func (d Deployment) scheme() string {
	if d.Secure || strings.HasPrefix(strings.ToLower(d.BaseURL), "https://") {
		return "https://"
	}
	return "http://"
}
