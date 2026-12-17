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
	// Home is whether this is the region that also answers at the domain's
	// own names, those with no region.
	Home bool
}

// host is the host of one service of the deployment, app or mcp.
func (d Deployment) host(service string) string {
	if d.Region != "" {
		service = d.Region + "." + service
	}
	return service + "." + d.Domain
}

// hostsOf are every host of one service of the deployment, the one handed out
// first.
func (d Deployment) hostsOf(service string) []string {
	names := []string{strings.ToLower(d.host(service))}
	if d.Region != "" && d.Home {
		names = append(names, strings.ToLower(service+"."+d.Domain))
	}
	return names
}

// AppURL is the web app's.
func (d Deployment) AppURL() string { return d.BaseURL }

// DefaultAppURL is the web app's at its region's host, for a deployment in a
// region that was given no BaseURL; none for any other.
func (d Deployment) DefaultAppURL() string {
	if d.Region == "" || !d.hasMCPHosts() {
		return ""
	}
	return d.scheme() + d.host("app")
}

// RegionAppURL is the web app's in a region, this one's included; none where
// regions have no hosts of their own.
func (d Deployment) RegionAppURL(region string) string {
	if region == d.Region {
		return d.AppURL()
	}
	d.Region = region
	return d.DefaultAppURL()
}

// OwnHosts are the hosts of the app and CoreMCP; none for a local domain.
func (d Deployment) OwnHosts() []string {
	if !d.hasMCPHosts() {
		return nil
	}
	return append(d.hostsOf("app"), d.hostsOf("mcp")...)
}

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

// CoreMCPHosts are the hosts CoreMCP answers on at every path; none for a
// local domain, which serves it at /mcp only.
func (d Deployment) CoreMCPHosts() []string {
	if d.Domain == "" || d.Domain == "localhost" || d.Domain == "127.0.0.1" {
		return nil
	}
	return d.hostsOf("mcp")
}

// IsWorkspaceMCP reports whether host looks like a workspace's MCP host, and
// is not CoreMCP's in a region, which has the same shape.
func (d Deployment) IsWorkspaceMCP(host string) bool {
	return IsWorkspaceMCP(host) && !slices.Contains(d.CoreMCPHosts(), Name(host))
}

// CertNames are the names the certificate covers: the app, CoreMCP and every
// workspace's MCP host. The home region's us.mcp.{domain} is left to
// *.mcp.{domain}: a CA refuses a name a wildcard in the same request covers.
func (d Deployment) CertNames() []string {
	names, mcps := d.hostsOf("app"), d.hostsOf("mcp")
	for _, mcp := range mcps {
		_, parent, _ := strings.Cut(mcp, ".")
		if !slices.Contains(mcps, parent) {
			names = append(names, mcp)
		}
	}
	for _, mcp := range mcps {
		names = append(names, "*."+mcp)
	}
	return names
}

// CertCovers reports whether host, without a port, is served over TLS here.
// Unlike Classify it takes a workspace host whose id does not parse: the
// request after the handshake or the redirect is what gets told so.
func (d Deployment) CertCovers(host string) bool {
	host = strings.ToLower(host)
	return slices.Contains(d.hostsOf("app"), host) || slices.ContainsFunc(d.hostsOf("mcp"), func(mcp string) bool {
		return host == mcp || strings.HasSuffix(host, "."+mcp)
	})
}

// hasMCPHosts reports whether each MCP server gets a host of its own.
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
