// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"errors"
	"net/http"

	"github.com/agentrq/agentrq/backend/internal/handler/mcppage"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/mcp/jsonrpc"
	"github.com/mustafaturan/monoflake"
)

// staticPath is the one MCP URL every workspace shares: the token names the
// workspace.
const staticPath = "/mcp/workspace"

const (
	msgUseSupervisor = "this token is for the supervisor MCP server: use /mcp, not " + staticPath
	msgWorkspaceGone = "this token's workspace is gone, or no longer yours: sign in again and choose another"
	msgURLGone       = "workspaces no longer have an MCP URL of their own: use " + staticPath + ", with the same token"
)

// mountStatic serves staticPath on every host. CoreMCP takes every path of its
// own hosts, so it is also registered there by name, which wins.
func (h *handler) mountStatic(mux *http.ServeMux, coreMCPHosts []string) {
	static := corsWrapper(h.staticHandler())
	for _, host := range append([]string{""}, coreMCPHosts...) {
		mux.Handle(host+staticPath, static)
		mux.Handle(host+staticPath+"/{$}", static)
	}
}

// staticHandler serves the workspace the token names.
func (h *handler) staticHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		logCall(r)
		if mcppage.Wants(r) {
			h.serveStaticPage(w, r)
			return
		}
		id := h.staticIdentity(r)
		token := getTokenVal(r)
		if token == "" {
			challengeUnauthorized(w, id, msgTokenRequired)
			return
		}
		claims, err := h.tokenSvc.ValidateAgentToken(r.Context(), token)
		if refuseOtherRegion(w, err) {
			return
		}
		// Nobody was refused: a client that is stops trying.
		if errors.Is(err, auth.ErrUnavailable) {
			sendJSONRPCError(w, auth.ErrUnavailable.Error(), jsonrpc.CodeInternalError, http.StatusServiceUnavailable)
			return
		}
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
		h.serveWorkspace(w, r, monoflake.IDFromBase62(workspace).Int64(), claims)
	})
}

// mountGone answers the URLs each workspace had of its own, and their OAuth
// endpoints and metadata, which agents started before the one URL still call.
// On CoreMCP's hosts its catch-all would otherwise challenge the client to sign
// in to the supervisor.
func mountGone(mux *http.ServeMux, coreMCPHosts []string) {
	gone := corsWrapper(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		sendJSONRPCError(w, msgURLGone, jsonrpc.CodeInvalidRequest, http.StatusGone)
	}))
	for _, host := range append([]string{""}, coreMCPHosts...) {
		mux.Handle(host+"/mcp/{workspaceID}", gone)
		mux.Handle(host+"/mcp/{workspaceID}/{rest...}", gone)
		mux.Handle(host+"/.well-known/oauth-protected-resource/mcp/{workspaceID}", gone)
		mux.Handle(host+"/.well-known/oauth-authorization-server/mcp/{workspaceID}", gone)
	}
}
