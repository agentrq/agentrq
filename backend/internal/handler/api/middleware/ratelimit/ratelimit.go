// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package ratelimit

import (
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/callingagent"
	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/clientip"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	zlog "github.com/rs/zerolog/log"
)

// Limits are what may be sent in one window.
type Limits struct {
	// PerIP is one address's, its agents' requests left out.
	PerIP int
	// PerUser is one signed-in person's, their agents' left out.
	PerUser int
	// PerAgent is one person's agent in one workspace. Zero is PerUser.
	PerAgent int
	// PerUserAgents is all agents of one person together, which is what stops
	// somebody who makes many workspaces. Zero is agentsOfUser times PerUser,
	// or PerAgent when that is more.
	PerUserAgents int
	Window        time.Duration
}

const agentsOfUser = 5

// filled is l with the limits left out following PerUser, so a server that
// raised that one before the others existed gives its agents no less.
func (l Limits) filled() Limits {
	if l.PerAgent <= 0 {
		l.PerAgent = l.PerUser
	}
	if l.PerUserAgents <= 0 {
		l.PerUserAgents = math.MaxInt
		if l.PerUser <= math.MaxInt/agentsOfUser {
			l.PerUserAgents = max(l.PerUser*agentsOfUser, l.PerAgent)
		}
	}
	return l
}

type clientInfo struct {
	requestCount int
	windowStart  time.Time
}

// limit is one count a request falls under.
type limit struct {
	// name ends the limit's own X-RateLimit headers.
	name string
	key  string
	max  int
	// refusal is what a refused client is told; wait is in seconds.
	refusal func(wait string) string
	info    *clientInfo
}

func (l limit) remaining() int { return l.max - l.info.requestCount }

func (l limit) setHeaders(h http.Header, suffix string, window time.Duration) {
	h.Set("X-RateLimit-Limit"+suffix, strconv.Itoa(l.max))
	h.Set("X-RateLimit-Remaining"+suffix, strconv.Itoa(l.remaining()))
	h.Set("X-RateLimit-Reset"+suffix, strconv.FormatInt(l.info.windowStart.Add(window).Unix(), 10))
}

func says(text string) func(string) string {
	return func(string) string { return text }
}

// tellsAgent is for a model to read, which its MCP client passes the answer to.
func tellsAgent(whose string) func(string) string {
	return func(wait string) string {
		return "Too many requests from " + whose + ". Nothing was done. Wait " + wait + " seconds, then send the same call again."
	}
}

// New limits what each client sends. It knows an agent only behind
// callingagent.Middleware; without it, an agent counts for its address.
func New(enabled bool, limits Limits, tokenSvc auth.TokenService, authn auth.Authenticator) func(http.Handler) http.Handler {
	if !enabled {
		return func(next http.Handler) http.Handler {
			return next
		}
	}
	limits = limits.filled()
	window := limits.Window

	zlog.Info().
		Int("maxPerIP", limits.PerIP).
		Int("maxPerUser", limits.PerUser).
		Int("maxPerAgent", limits.PerAgent).
		Int("maxPerUserAgents", limits.PerUserAgents).
		Str("window", window.String()).
		Msg("[middleware/ratelimit] enabled")

	var mu sync.Mutex
	clients := make(map[string]*clientInfo)

	// Clean up old entries
	go func() {
		ticker := time.NewTicker(10 * time.Minute)
		for range ticker.C {
			mu.Lock()
			now := time.Now()
			for key, info := range clients {
				if now.Sub(info.windowStart) > window*2 {
					delete(clients, key)
				}
			}
			mu.Unlock()
		}
	}()

	// limitsOf are the counts a request falls under, the widest first for a
	// person and the narrowest first for an agent.
	limitsOf := func(r *http.Request) []limit {
		// Not its address's: many agents share one, with their person's browser.
		if agent, ok := callingagent.Of(r); ok {
			return []limit{
				// By person too: teammates' agents may share a workspace.
				{name: "Agent", key: "agent:" + agent.Person + ":" + agent.Workspace, max: limits.PerAgent, refusal: tellsAgent("this agent")},
				{name: "Agents", key: "agents:" + agent.Person, max: limits.PerUserAgents, refusal: tellsAgent("all of this person's agents together")},
			}
		}
		all := []limit{{name: "IP", key: "ip:" + clientip.FromRequest(r), max: limits.PerIP, refusal: says("ip ratelimited")}}
		if token := auth.SessionCookie(tokenSvc, auth.CookieValues(r, "at")); token != "" {
			if who, err := authn.Authenticate(r.Context(), token); err == nil && who.PersonID != "" {
				all = append(all, limit{name: "User", key: "user:" + who.PersonID, max: limits.PerUser, refusal: says("user ratelimited")})
			}
		}
		return all
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			all := limitsOf(r)
			now := time.Now()

			mu.Lock()
			for i := range all {
				info := clients[all[i].key]
				if info == nil || now.Sub(info.windowStart) >= window {
					info = &clientInfo{windowStart: now}
					clients[all[i].key] = info
				}
				all[i].info = info
				if info.requestCount >= all[i].max {
					// Counted nowhere, so what one limit refuses uses up no other.
					mu.Unlock()
					refuse(w, all[i], info.windowStart.Add(window).Sub(now))
					return
				}
			}
			tightest := all[0]
			for _, l := range all {
				l.info.requestCount++
				l.setHeaders(w.Header(), "-"+l.name, window)
				// A person's own limit is the one to show, even while their
				// address has less left.
				if l.name == "User" || l.remaining() < tightest.remaining() {
					tightest = l
				}
			}
			tightest.setHeaders(w.Header(), "", window)
			mu.Unlock()
			next.ServeHTTP(w, r)
		})
	}
}

func refuse(w http.ResponseWriter, l limit, d time.Duration) {
	wait := retryAfter(d)
	zlog.Warn().Str("key", l.key).Msg("[middleware/ratelimit] " + l.name + " ratelimit reached")
	w.Header().Set("Retry-After", wait)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusTooManyRequests)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{
			"message": l.refusal(wait),
			"code":    http.StatusTooManyRequests,
		},
	})
}

// retryAfter is the Retry-After value for a client that may try again in d:
// whole seconds, rounded up so it never asks back a moment too soon.
func retryAfter(d time.Duration) string {
	s := int64(math.Ceil(d.Seconds()))
	if s < 1 {
		s = 1
	}
	return strconv.FormatInt(s, 10)
}
