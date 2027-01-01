// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package callingagent tells the throttles which agent a request comes from.
package callingagent

import (
	"cmp"
	"context"
	"net"
	"net/http"
	"slices"
	"strings"

	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

// maxToken is well above any token the server signs. A longer one is not read:
// this runs before the flood guard can block anybody.
const maxToken = 4096

// endpoints are the paths that read an agent's token, on every host. CoreMCP
// answers on its own hosts' root as well. Anywhere else a token earns nothing:
// added to a sign-in or a file's URL, it would lift the limit of its address.
var endpoints = []string{"/mcp", "/mcp/workspace", "/mcp/workspace/", "/api/acp/v1"}

// Agent is who a request's agent token was made for, and its workspace, both in
// base62. Workspace is empty for a supervisor token that names none.
type Agent struct {
	Person    string
	Workspace string
}

type ctxKey struct{}

// Middleware reads each request's agent token once, for Of. It reads no
// database and asks no add-on, so a token may name an agent here and still be
// refused by the endpoint. Only for a server whose rate limiter runs: nothing
// else limits the agents the flood guard then lets by. mcpHosts are
// hosts.Deployment.CoreMCPHosts.
func Middleware(tokens auth.TokenService, mcpHosts []string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if readsToken(r, mcpHosts) {
				if a, ok := read(tokens, presented(r)); ok {
					r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, a))
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// Of is the agent Middleware found, false for any other request.
func Of(r *http.Request) (Agent, bool) {
	a, ok := r.Context().Value(ctxKey{}).(Agent)
	return a, ok
}

func readsToken(r *http.Request, mcpHosts []string) bool {
	if slices.Contains(endpoints, r.URL.Path) {
		return true
	}
	return (r.URL.Path == "/" || r.URL.Path == "") && slices.Contains(mcpHosts, hostOf(r.Host))
}

// hostOf is a Host header's name, without its port.
func hostOf(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.ToLower(host)
}

// presented is the token the MCP endpoints would read, in their order. A query
// too long for a token is not parsed for one, and names nobody.
func presented(r *http.Request) string {
	if len(r.URL.RawQuery) > 2*maxToken {
		return ""
	}
	if r.URL.RawQuery != "" {
		if token := r.URL.Query().Get("token"); token != "" {
			return token
		}
	}
	if token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		return token
	}
	return ""
}

func read(tokens auth.TokenService, token string) (Agent, bool) {
	if token == "" || len(token) > maxToken {
		return Agent{}, false
	}
	claims, err := tokens.AgentClaimsUnasked(token)
	// The signature is not enough: an OAuth client id has the same key, and
	// anybody may register one.
	if err != nil || claims.Subject == "" || !auth.HasAudience(claims, "access") && !auth.HasAudience(claims, auth.SupervisorLaunchToken) {
		return Agent{}, false
	}
	workspace, err := auth.WorkspaceOf(claims)
	if err != nil && !auth.IsSupervisor(claims) {
		return Agent{}, false
	}
	return Agent{Person: cmp.Or(claims.Member, claims.Subject), Workspace: workspace}, true
}
