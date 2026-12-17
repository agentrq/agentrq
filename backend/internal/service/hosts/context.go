// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package hosts

import (
	"context"
	"net/http"
	"strings"
)

// Own says a host of this kind is one of the deployment's names, under DNS
// its operator controls: never a loopback or tunnel host, nor any host on a
// server with no domain set.
func (k Kind) Own() bool { return k != NotOurs && k != Unchecked }

// OwnPort says host, as a request names it, has no port or BaseURL's: what a
// reverse proxy in front of the deployment passes on. Any other port is not
// how the deployment is reached.
func (d Deployment) OwnPort(host string) bool {
	_, port, _ := strings.Cut(host, ":")
	return port == "" || ":"+port == d.basePort()
}

type ownHostKey struct{}

// WithOwnHost marks a request whose host Classify found Own, at OwnPort.
func WithOwnHost(ctx context.Context) context.Context {
	return context.WithValue(ctx, ownHostKey{}, true)
}

// IsOwnHost says WithOwnHost marked r: its host names this deployment, so a
// reverse proxy on the same machine may bring it in over loopback.
func IsOwnHost(r *http.Request) bool {
	own, _ := r.Context().Value(ownHostKey{}).(bool)
	return own
}
