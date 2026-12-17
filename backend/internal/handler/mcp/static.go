// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"net/http"

	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/mcp/jsonrpc"
	"github.com/mustafaturan/monoflake"
)

// staticPath is the one MCP URL every workspace shares: the token names the
// workspace. staticSegment is its last part, which also reads as base62.
const (
	staticSegment = "workspace"
	staticPath    = "/mcp/" + staticSegment
)

const (
	msgUseSupervisor = "this token is for the supervisor MCP server: use /mcp, not " + staticPath
	msgWorkspaceGone = "this token's workspace is gone, or no longer yours: sign in again and choose another"
)

// mountStatic serves staticPath on every host. CoreMCP takes every path of its
// own host, so it is also registered there by name, which wins.
func (h *handler) mountStatic(mux *http.ServeMux, coreMCPHost string) {
	static := corsWrapper(h.staticHandler())
	hosts := []string{""}
	if coreMCPHost != "" {
		hosts = append(hosts, coreMCPHost)
	}
	for _, host := range hosts {
		mux.Handle(host+staticPath, static)
		mux.Handle(host+staticPath+"/{$}", static)
	}
}

// staticHandler serves the workspace the token names.
func (h *handler) staticHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		logCall(r)
		id := staticIdentity(r)
		token := getTokenVal(r)
		if token == "" {
			challengeUnauthorized(w, id, msgTokenRequired)
			return
		}
		claims, err := h.tokenSvc.ValidateToken(token)
		if err != nil {
			challengeUnauthorized(w, id, msgUnauthorized)
			return
		}
		// Before WorkspaceOf, which answers for a launch token too. Not a
		// challenge: signing in again would not make it the right URL.
		if auth.IsSupervisor(claims) {
			sendJSONRPCError(w, msgUseSupervisor, jsonrpc.CodeInvalidRequest, http.StatusForbidden)
			return
		}
		workspace, err := auth.WorkspaceOf(claims)
		if err != nil || claims.Subject == "" || !auth.HasAudience(claims, "access") {
			challengeUnauthorized(w, id, msgUnauthorized)
			return
		}
		// A challenge, unlike on a workspace's own URL: signing in again lets
		// the person choose another workspace.
		h.serveWorkspace(w, r, monoflake.IDFromBase62(workspace).Int64(), claims, func(w http.ResponseWriter) {
			challengeUnauthorized(w, id, msgWorkspaceGone)
		})
	})
}
