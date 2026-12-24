// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package hosts is the one place that knows the host names this server is
// served at: what a request's host is, and the URLs and certificate names
// built from the domain.
package hosts

import (
	"net"
	"net/url"
	"slices"
	"strings"
)

// Deployment is where this server is served: its names and URLs.
type Deployment struct {
	Domain  string
	BaseURL string
	// BasePath is the path the web app is served under in every region, as in
	// /agentrq; BaseURL has it already.
	BasePath string
	// Secure hands the MCP hosts out as https, as an https BaseURL does.
	Secure bool
	// Region comes before each host name, as in us.app.example.com. Empty,
	// the names are the domain's own.
	Region string
	// Home is whether this is the region that also answers at the domain's
	// own names, those with no region.
	Home bool
	// MCPHost, lowercase, names the MCP servers' host in full. Empty, they
	// are at mcp.<domain>. BaseURL's host serves them under /mcp alongside the
	// web app; any other host answers them at every path. Set, the web app's
	// host is BaseURL's, not app.<domain>, and there are no regions.
	MCPHost string
}

// appHosts are the web app's hosts, the one handed out first.
func (d Deployment) appHosts() []string {
	if d.MCPHost != "" {
		return []string{d.baseHost()}
	}
	return d.hostsOf("app")
}

// mcpHosts are the hosts that answer MCP at every path: none when the MCP
// servers share the web app's host, where they are under /mcp.
func (d Deployment) mcpHosts() []string {
	switch d.MCPHost {
	case "":
		return d.hostsOf("mcp")
	case d.baseHost():
		return nil
	}
	return []string{d.MCPHost}
}

// baseHost is BaseURL's host, lowercase and without its port.
func (d Deployment) baseHost() string {
	if u, err := url.Parse(d.BaseURL); err == nil {
		return strings.ToLower(u.Hostname())
	}
	return ""
}

// ownNames are the web app's hosts and then the MCP hosts, each once.
func (d Deployment) ownNames() []string {
	names := d.appHosts()
	for _, h := range d.mcpHosts() {
		if !slices.Contains(names, h) {
			names = append(names, h)
		}
	}
	return names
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

// AppOrigins are the origins the web app's links may start with: BaseURL's,
// then each of its hosts', at BaseURL's port. They are lowercase and have no
// path.
func (d Deployment) AppOrigins() []string {
	var origins []string
	if u, err := url.Parse(d.BaseURL); err == nil && u.Host != "" {
		origins = append(origins, strings.ToLower(u.Scheme+"://"+u.Host))
	}
	if !d.hasMCPHosts() || d.MCPHost != "" {
		return origins
	}
	for _, h := range d.hostsOf("app") {
		if o := d.scheme() + h + d.basePort(); !slices.Contains(origins, o) {
			origins = append(origins, o)
		}
	}
	return origins
}

// SignInOrigin is the web app's origin a sign-in addressed at host finishes
// at, for its session to land where it started: in the home region, which
// answers at its region's host and at the one with no region, the one of those
// host is. None elsewhere, and for any other host, which the request names and
// so is never taken; such a sign-in finishes at BaseURL's.
func (d Deployment) SignInOrigin(host string) string {
	if d.Region == "" || !d.Home {
		return ""
	}
	host = strings.ToLower(host)
	for _, o := range d.AppOrigins() {
		if u, err := url.Parse(o); err == nil && u.Host == host {
			return o
		}
	}
	return ""
}

// SignInURLs are the web app's addresses a sign-in finishes at, AppURL first:
// in the home region, also its other host's, at which each provider needs a
// callback URL of its own.
func (d Deployment) SignInURLs() []string {
	urls := []string{d.AppURL()}
	if d.Region == "" || !d.Home {
		return urls
	}
	for _, o := range d.AppOrigins() {
		if u := o + d.BasePath; !slices.Contains(urls, u) {
			urls = append(urls, u)
		}
	}
	return urls
}

// OwnAppURL is the web app's at its region's own host, at BaseURL's port and
// with the base path: in the home region, not the host with no region, which
// another region may answer at later. BaseURL without regions.
func (d Deployment) OwnAppURL() string {
	if d.Region == "" || !d.hasMCPHosts() {
		return d.AppURL()
	}
	return d.scheme() + strings.ToLower(d.host("app")) + d.basePort() + d.BasePath
}

// basePort is BaseURL's port as ":port", or none.
func (d Deployment) basePort() string {
	if u, err := url.Parse(d.BaseURL); err == nil && u.Port() != "" {
		return ":" + u.Port()
	}
	return ""
}

// LicenseDomain is the domain, lowercase, that one license key names for every
// region; none for a local domain, which no key names.
func (d Deployment) LicenseDomain() string {
	if !d.hasMCPHosts() {
		return ""
	}
	return strings.ToLower(d.Domain)
}

// AppInDomain reports whether the web app's host is the domain or under it.
func (d Deployment) AppInDomain() bool { return d.inDomain(d.baseHost()) }

// DefaultAppURL is the web app's at its region's host, for a deployment in a
// region that was given no BaseURL; none for any other.
func (d Deployment) DefaultAppURL() string {
	if d.Region == "" || !d.hasMCPHosts() {
		return ""
	}
	return d.appHostURL()
}

// appHostURL is the web app's at its host, whatever BaseURL is.
func (d Deployment) appHostURL() string { return d.scheme() + d.host("app") + d.BasePath }

// RegionAppURL is the web app's in a region, this one's included; none where
// regions have no hosts of their own.
func (d Deployment) RegionAppURL(region string) string {
	if region == d.Region {
		return d.AppURL()
	}
	d.Region = region
	return d.DefaultAppURL()
}

// OwnHosts are the hosts of the app and CoreMCP; none for a local domain
// unless MCPHost names them.
func (d Deployment) OwnHosts() []string {
	if d.MCPHost != "" {
		return d.ownNames()
	}
	if !d.hasMCPHosts() {
		return nil
	}
	return append(d.hostsOf("app"), d.hostsOf("mcp")...)
}

// CoreMCPURL is the account-wide MCP server's: under BaseURL on a local
// domain, and on the web app's own host when MCPHost is it.
func (d Deployment) CoreMCPURL() string {
	switch {
	case d.MCPHost != "" && d.MCPHost != d.baseHost():
		return d.scheme() + d.MCPHost + d.basePort() + "/mcp"
	case d.MCPHost == "" && d.hasMCPHosts():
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
	if d.MCPHost != "" {
		return d.mcpHosts()
	}
	if d.Domain == "" || d.Domain == "localhost" || d.Domain == "127.0.0.1" {
		return nil
	}
	return d.hostsOf("mcp")
}

// CertNames are the names the certificate covers: the app's and the MCP hosts.
func (d Deployment) CertNames() []string {
	if d.MCPHost != "" {
		return d.ownNames()
	}
	return append(d.hostsOf("app"), d.hostsOf("mcp")...)
}

// CertCovers reports whether host, without a port, is served over TLS here.
func (d Deployment) CertCovers(host string) bool {
	return slices.Contains(d.CertNames(), strings.ToLower(host))
}

// IsMCPHost reports whether host, with or without a port, is one that answers
// MCP at every path, where the OAuth endpoints are at the root. Without
// MCPHost it goes by the host's shape, as IsMCP does: behind a proxy or a
// tunnel it need not be under the domain.
func (d Deployment) IsMCPHost(host string) bool {
	if d.MCPHost == "" {
		return IsMCP(host)
	}
	return slices.Contains(d.mcpHosts(), Name(host))
}

// Origin is the origin a request to host was addressed at, as Origin has it,
// and over https at the deployment's own hosts when BaseURL is: with MCPHost
// set, those are where the MCP URL it hands out points, whose OAuth metadata
// must name https even when the proxy in front says nothing of the scheme.
func (d Deployment) Origin(host string, secure bool) string {
	if d.MCPHost != "" && d.scheme() == "https://" && slices.Contains(d.ownNames(), Name(host)) {
		secure = true
	}
	return Origin(host, secure)
}

// cookieDomain reports whether the domain can be a cookie's, as the web
// app's sign-in decides it.
func (d Deployment) cookieDomain() bool {
	domain := strings.ToLower(d.Domain)
	return domain != "" && !strings.HasPrefix(domain, "localhost") && !strings.Contains(domain, ":") && net.ParseIP(domain) == nil
}

// basePathOf is the path BaseURL carries, if any, and else BasePath.
func (d Deployment) basePathOf() string {
	if u, err := url.Parse(d.BaseURL); err == nil && strings.Trim(u.Path, "/") != "" {
		return u.Path
	}
	return d.BasePath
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
