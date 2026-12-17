// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package hosts

import "strings"

// The MCP handlers describe themselves at the host a request came in on, by
// its shape alone: behind a proxy or a tunnel it need not be under the
// configured domain.

// IsMCP reports whether host looks like the MCP host.
func IsMCP(host string) bool { return strings.Contains(host, "mcp.") }

// Origin is the origin a request was addressed at. secure is whether it
// arrived over https; an MCP host is always served over it.
func Origin(host string, secure bool) string {
	if secure || IsMCP(host) {
		return "https://" + host
	}
	return "http://" + host
}
