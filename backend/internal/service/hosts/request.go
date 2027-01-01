// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package hosts

import (
	"net"
	"net/url"
	"slices"
	"strings"
)

// The MCP handlers describe themselves at the host a request came in on, by
// its shape alone: behind a proxy or a tunnel it need not be under the
// configured domain.

// IsMCP reports whether host looks like the MCP host: its first label is mcp,
// or its second, after a region's id. A label that only ends in mcp, as in
// app.notmcp.example.com, is not.
func IsMCP(host string) bool {
	labels := strings.SplitN(Name(host), ".", 3)
	return len(labels) > 1 && (labels[0] == "mcp" || len(labels) > 2 && labels[1] == "mcp")
}

// ReturnURL is the address of path, with its query, for a person to come back
// to after signing in. At the web app's own host it starts with baseURL, whose
// base path the proxy in front took off the request; at any other it is origin.
func ReturnURL(origin, baseURL, host, path string) string {
	if u, err := url.Parse(baseURL); err == nil && strings.EqualFold(u.Host, host) {
		origin = baseURL
	}
	return origin + path
}

// Origin is the origin a request was addressed at. secure is whether it
// arrived over https; an MCP host is always served over it.
func Origin(host string, secure bool) string {
	if secure || IsMCP(host) {
		return "https://" + host
	}
	return "http://" + host
}

// Muxed reports whether http.ServeMux gives a request for host to a pattern of
// one of names: it drops the port and matches the rest as written, so unlike
// Name this keeps the case.
func Muxed(host string, names []string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return slices.Contains(names, host)
}
