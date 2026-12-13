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

// New wraps next; a nil lic locks nothing.
func New(lic Stater) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if lic == nil {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !guarded(r.URL.Path) {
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

// guarded is a path the lock refuses: the users' API, but for its sign-in
// and session routes, which the app shows the lock from, and the agents'
// MCP servers.
func guarded(path string) bool {
	switch {
	case strings.HasPrefix(path, "/api/v1/auth/"):
		return false
	case strings.HasPrefix(path, "/api/"), path == "/mcp", strings.HasPrefix(path, "/mcp/"):
		return true
	}
	return false
}
