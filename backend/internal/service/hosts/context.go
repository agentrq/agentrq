// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package hosts

import (
	"context"
	"net/http"
	"strings"
)

// Own says a host of this kind names the deployment itself, under DNS its
// operator controls: the domain, the app's or the MCP host. Never a loopback
// or tunnel host, nor an allowed host, which a wildcard may give to others.
func (k Kind) Own() bool { return k == Domain || k == App || k == CoreMCP }

// Proxied says a reverse proxy in front of the deployment may bring host, one
// of its own, in over loopback: the deployment has names of its own, which a
// local one has not, and host has no port, its scheme's own or BaseURL's. Any
// other port is not how the deployment is reached.
func (d Deployment) Proxied(host string) bool {
	_, port, _ := strings.Cut(host, ":")
	return d.hasMCPHosts() && (port == "" || port == d.defaultPort() || ":"+port == d.basePort())
}

// defaultPort is the port the scheme's URLs leave out.
func (d Deployment) defaultPort() string {
	if d.scheme() == "https://" {
		return "443"
	}
	return "80"
}

type ownHostKey struct{}

// WithOwnHost marks a request whose host Classify found Own, and Proxied.
func WithOwnHost(ctx context.Context) context.Context {
	return context.WithValue(ctx, ownHostKey{}, true)
}

// IsOwnHost says WithOwnHost marked r: its host names this deployment, so a
// reverse proxy on the same machine may bring it in over loopback.
func IsOwnHost(r *http.Request) bool {
	own, _ := r.Context().Value(ownHostKey{}).(bool)
	return own
}
