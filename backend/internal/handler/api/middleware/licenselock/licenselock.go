// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package licenselock refuses the users' API and the agents' MCP servers
// while the server's license is locked: a licensed edition whose key expired
// past its grace, or does not hold. The admin pages, where a new key is
// saved, sign-in, and the web app itself stay open.
package licenselock

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strings"

	"github.com/agentrq/agentrq/backend/internal/service/license"
)

// Header marks a refusal as the lock's, for the web app to show its page.
const Header = "X-AgentRQ-License"

// Stater is the part of license.Service the lock reads.
type Stater interface {
	State(ctx context.Context) license.State
}

// Message is what a locked server tells its users and agents.
func Message(st license.State) string {
	if st.Status == license.StatusExpired {
		return "This server's license has expired. Ask the server's admin to renew it."
	}
	return "This server's license is not valid. Ask the server's admin."
}

// New wraps next; a nil lic locks nothing. mcpHost is the host CoreMCP
// answers on at every path (hosts.Deployment.CoreMCPHost), none on a local domain.
func New(lic Stater, mcpHost string) func(http.Handler) http.Handler {
	mcpHost = strings.ToLower(mcpHost)
	return func(next http.Handler) http.Handler {
		if lic == nil {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !guarded(r, mcpHost) {
				next.ServeHTTP(w, r)
				return
			}
			st := lic.State(r.Context())
			if !st.Locked {
				next.ServeHTTP(w, r)
				return
			}
			var body struct {
				Error struct {
					Message string `json:"message"`
					Code    int    `json:"code"`
				} `json:"error"`
			}
			body.Error.Message, body.Error.Code = Message(st), http.StatusForbidden
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set(Header, "locked")
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(body)
		})
	}
}

// guarded is a request the lock refuses: the users' API, but for its sign-in
// and session routes, which the app shows the lock from; Slack, where users
// work too; and the agents' MCP servers, which include every path on
// CoreMCP's own host: it serves MCP at "/", which the paths alone would let
// through. The path is compared in lower case, as Fiber routes it.
func guarded(r *http.Request, mcpHost string) bool {
	path := strings.ToLower(r.URL.Path)
	switch {
	case mcpHost != "" && hostOf(r.Host) == mcpHost:
		return true
	case strings.HasPrefix(path, "/api/v1/auth/"):
		return false
	case strings.HasPrefix(path, "/api/"), strings.HasPrefix(path, "/slack/"), path == "/mcp", strings.HasPrefix(path, "/mcp/"):
		return true
	}
	return false
}

// hostOf is a request's host, lowercase and without its port, as the server
// routes it.
func hostOf(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.ToLower(host)
}
