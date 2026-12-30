// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"net/http"

	"github.com/agentrq/agentrq/backend/internal/handler/mcppage"
	"github.com/agentrq/agentrq/backend/internal/handler/requestbody"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	mcpsvc "github.com/agentrq/agentrq/backend/internal/service/mcp"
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
		// A member's token is asked of an add-on, which may hang: an answer to
		// the server's ping waits for it no longer than the server does.
		var held *requestbody.Held
		defer func() { held.Close() }()
		check := r.Context()
		if c, err := h.tokenSvc.AgentClaimsUnasked(token); err == nil && c.Member != "" && r.Method == http.MethodPost {
			var ok bool
			held, ok = requestbody.ReadFiles(w, r)
			if !ok {
				return
			}
			if isPingAnswer(held.Small()) {
				var cancel context.CancelFunc
				check, cancel = context.WithTimeout(check, pingCheckTimeout)
				defer cancel()
			}
		}
		claims, err := h.tokenSvc.ValidateAgentToken(check, token)
		if refuseOtherRegion(w, err) {
			return
		}
		// With no answer about a member, their connected agent is still served
		// what the server must not refuse it.
		unasked := errors.Is(err, auth.ErrUnavailable)
		if unasked {
			claims, err = h.tokenSvc.AgentClaimsUnasked(token)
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
		var body []byte
		if r.Method == http.MethodPost {
			if held == nil {
				var ok bool
				held, ok = requestbody.ReadFiles(w, r)
				if !ok {
					return
				}
			}
			var leave func()
			body, leave, err = held.Turn(r.Context())
			if err != nil {
				http.Error(w, err.Error(), http.StatusServiceUnavailable)
				return
			}
			defer leave()
			r.Body = mcpsvc.HeldBody(body)
		}
		workspaceID := monoflake.IDFromBase62(workspace).Int64()
		if !unasked {
			h.serveWorkspace(w, r, workspaceID, claims, body)
			return
		}
		if !h.serveUnchecked(w, r, workspaceID, claims, body) {
			// Nobody was refused: a client that is stops trying.
			sendJSONRPCError(w, auth.ErrUnavailable.Error(), jsonrpc.CodeInternalError, http.StatusServiceUnavailable)
		}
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
