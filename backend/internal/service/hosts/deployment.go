// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package hosts is the one place that knows the host names this server is
// served at: what a request's host is, and the URLs and certificate names
// built from the domain.
package hosts

import (
	"strconv"
	"strings"

	"github.com/mustafaturan/monoflake"
)

// Deployment is where this server is served: its names and URLs.
type Deployment struct {
	Domain  string
	BaseURL string
	// Secure is whether the MCP hosts are handed out as https.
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

// WorkspaceMCPURL is a workspace's own MCP server's: a host of its own, or a
// path on BaseURL for a deployment with no domain.
func (d Deployment) WorkspaceMCPURL(workspaceID int64) string {
	if d.hasMCPHosts() {
		// Base36, as a host name does not tell upper case from lower.
		return d.scheme() + strconv.FormatInt(workspaceID, 36) + "." + d.host("mcp")
	}
	return d.BaseURL + "/mcp/" + monoflake.ID(workspaceID).String()
}

// CoreMCPHost is the host CoreMCP answers on at every path; none for a local
// domain, which serves it at /mcp only.
func (d Deployment) CoreMCPHost() string {
	if d.Domain == "" || d.Domain == "localhost" || d.Domain == "127.0.0.1" {
		return ""
	}
	return d.host("mcp")
}

// CertNames are the names the certificate covers: the app, CoreMCP and every
// workspace's MCP host.
func (d Deployment) CertNames() []string {
	mcp := strings.ToLower(d.host("mcp"))
	return []string{strings.ToLower(d.host("app")), mcp, "*." + mcp}
}

// CertCovers reports whether host, without a port, is served over TLS here.
// Unlike Classify it takes a workspace host whose id does not parse: the
// request after the handshake or the redirect is what gets told so.
func (d Deployment) CertCovers(host string) bool {
	host = strings.ToLower(host)
	mcp := strings.ToLower(d.host("mcp"))
	return host == strings.ToLower(d.host("app")) || host == mcp || strings.HasSuffix(host, "."+mcp)
}

// hasMCPHosts reports whether each MCP server gets a host of its own.
func (d Deployment) hasMCPHosts() bool {
	return d.Domain != "" && !strings.HasPrefix(d.Domain, "localhost") && !strings.HasPrefix(d.Domain, "127.0.0.1")
}

func (d Deployment) scheme() string {
	if d.Secure {
		return "https://"
	}
	return "http://"
}
