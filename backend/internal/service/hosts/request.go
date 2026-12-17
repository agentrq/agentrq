// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package hosts

import (
	"net/url"
	"strings"
)

// The MCP handlers describe themselves at the host a request came in on, by
// its shape alone: behind a proxy or a tunnel it need not be under the
// configured domain.

// IsMCP reports whether host looks like an MCP host, CoreMCP's or a
// workspace's.
func IsMCP(host string) bool { return strings.Contains(host, "mcp.") }

// IsWorkspaceMCP reports whether host looks like a workspace's MCP host.
func IsWorkspaceMCP(host string) bool { return strings.Contains(host, ".mcp.") }

// WorkspaceID is the workspace a host like {id}.mcp.{domain} names, 0 for
// none.
func WorkspaceID(host string) int64 {
	parts := strings.Split(host, ".")
	if len(parts) < 3 || parts[1] != "mcp" {
		return 0
	}
	if id, ok := parseWorkspaceLabel(parts[0]); ok {
		return id
	}
	return 0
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
