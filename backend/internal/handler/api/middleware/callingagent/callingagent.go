// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package callingagent tells the throttles which agent a request comes from.
package callingagent

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

// maxToken is well above any token the server signs. A longer one is not read:
// this runs before the flood guard can block anybody.
const maxToken = 4096

// endpoints are the mux's patterns that read an agent's token, on every host.
// CoreMCP also takes whatever no other route of its own hosts does. Anywhere
// else a token earns nothing: added to a sign-in or a file's URL, it would lift
// the limit of its address.
var endpoints = []string{"/mcp", "/mcp/workspace", "/mcp/workspace/{$}", acpEndpoint}

// acpEndpoint reads the token from the header alone.
const acpEndpoint = "/api/acp/v1"

// Agent is who a request's agent token was made for, and its workspace, both in
// base62. Workspace is empty for a supervisor token that names none.
type Agent struct {
	Person    string
	Workspace string
}

type ctxKey struct{}

// Key names a among the clients a throttle counts.
func (a Agent) Key() string { return "agent:" + a.Person + ":" + a.Workspace }

// Middleware reads each request's agent token once, for Of. It reads no
// database and asks no add-on, so a token may name an agent here and still be
// refused by the endpoint. Only for a server whose rate limiter runs: nothing
// else limits all agents of one person. route answers the mux's pattern a
// request goes to, and mcpHosts are hosts.Deployment.CoreMCPHosts.
func Middleware(tokens auth.TokenService, route func(*http.Request) string, mcpHosts []string) func(http.Handler) http.Handler {
	patterns := slices.Clone(endpoints)
	for _, host := range mcpHosts {
		patterns = append(patterns, host+"/")
		for _, e := range endpoints {
			patterns = append(patterns, host+e)
		}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.RawQuery != "" || r.Header.Get("Authorization") != "" {
				if pattern := route(r); slices.Contains(patterns, pattern) {
					if a, ok := read(tokens, presented(r, strings.HasSuffix(pattern, acpEndpoint))); ok {
						r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, a))
					}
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

// Refusal is what an agent over a limit is told. A model reads it: its MCP
// client passes the answer on. wait is in seconds.
func Refusal(whose, wait string) string {
	return "Too many requests from " + whose + ". Nothing was done. Wait " + wait + " seconds, then send the same call again."
}

// presented is the token the endpoint would read: MCP's the query's before the
// header's. A query too long for a token is not parsed for one, and names
// nobody.
func presented(r *http.Request, headerOnly bool) string {
	if !headerOnly && r.URL.RawQuery != "" {
		if len(r.URL.RawQuery) > 2*maxToken {
			return ""
		}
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
