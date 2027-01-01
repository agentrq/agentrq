// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package ratelimit

import (
	"cmp"
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/clientip"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	zlog "github.com/rs/zerolog/log"
)

type clientInfo struct {
	requestCount int
	windowStart  time.Time
}

func New(enabled bool, maxPerIP int, maxPerUser int, window time.Duration, tokenSvc auth.TokenService, authn auth.Authenticator) func(http.Handler) http.Handler {
	if !enabled {
		return func(next http.Handler) http.Handler {
			return next
		}
	}

	zlog.Info().
		Int("maxPerIP", maxPerIP).
		Int("maxPerUser", maxPerUser).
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

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := clientip.FromRequest(r)
			ipKey := "ip:" + ip

			// Extract User ID if authenticated
			userKey := ""

			// 1. Try resolving authenticated User ID from JWT cookie
			if token := auth.SessionCookie(tokenSvc, auth.CookieValues(r, "at")); token != "" {
				if who, err := authn.Authenticate(r.Context(), token); err == nil && who.PersonID != "" {
					userKey = "user:" + who.PersonID
				}
			}

			// 2. Try resolving from Authorization header
			if userKey == "" {
				if authHeader := r.Header.Get("Authorization"); authHeader != "" {
					tokenStr := strings.TrimPrefix(authHeader, "Bearer ")
					tokenStr = strings.TrimSpace(tokenStr)
					userKey = agentKey(tokenSvc, tokenStr)
				}
			}

			// 3. Try resolving from query parameters
			if userKey == "" {
				if tokenStr := r.URL.Query().Get("token"); tokenStr != "" {
					userKey = agentKey(tokenSvc, tokenStr)
				}
			}

			now := time.Now()

			mu.Lock()

			// Enforce IP-based rate limit first
			ipInfo, ipExists := clients[ipKey]
			if !ipExists {
				ipInfo = &clientInfo{
					requestCount: 0,
					windowStart:  now,
				}
				clients[ipKey] = ipInfo
			}

			if now.Sub(ipInfo.windowStart) >= window {
				ipInfo.requestCount = 0
				ipInfo.windowStart = now
			}

			ipInfo.requestCount++
			if ipInfo.requestCount > maxPerIP {
				mu.Unlock()
				zlog.Warn().Str("key", ipKey).Msg("[middleware/ratelimit] IP ratelimit reached")
				w.Header().Set("Retry-After", retryAfter(ipInfo.windowStart.Add(window).Sub(now)))
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusTooManyRequests)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"error": map[string]any{
						"message": "ip ratelimited",
						"code":    http.StatusTooManyRequests,
					},
				})
				return
			}

			// Enforce User-based rate limit next (if authenticated)
			var userInfo *clientInfo
			if userKey != "" {
				var userExists bool
				userInfo, userExists = clients[userKey]
				if !userExists {
					userInfo = &clientInfo{
						requestCount: 0,
						windowStart:  now,
					}
					clients[userKey] = userInfo
				}

				if now.Sub(userInfo.windowStart) >= window {
					userInfo.requestCount = 0
					userInfo.windowStart = now
				}

				userInfo.requestCount++
				if userInfo.requestCount > maxPerUser {
					// Revert IP count so blocked user requests don't waste the IP limit quota
					ipInfo.requestCount--
					mu.Unlock()
					zlog.Warn().Str("key", userKey).Msg("[middleware/ratelimit] User ratelimit reached")
					w.Header().Set("Retry-After", retryAfter(userInfo.windowStart.Add(window).Sub(now)))
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusTooManyRequests)
					_ = json.NewEncoder(w).Encode(map[string]any{
						"error": map[string]any{
							"message": "user ratelimited",
							"code":    http.StatusTooManyRequests,
						},
					})
					return
				}
			}

			// Set rate limit headers
			w.Header().Set("X-RateLimit-Limit-IP", strconv.Itoa(maxPerIP))
			w.Header().Set("X-RateLimit-Remaining-IP", strconv.Itoa(maxPerIP-ipInfo.requestCount))
			w.Header().Set("X-RateLimit-Reset-IP", strconv.FormatInt(ipInfo.windowStart.Add(window).Unix(), 10))

			if userKey != "" {
				w.Header().Set("X-RateLimit-Limit-User", strconv.Itoa(maxPerUser))
				w.Header().Set("X-RateLimit-Remaining-User", strconv.Itoa(maxPerUser-userInfo.requestCount))
				w.Header().Set("X-RateLimit-Reset-User", strconv.FormatInt(userInfo.windowStart.Add(window).Unix(), 10))

				// Set primary headers to User limits since it's the more specific limit
				w.Header().Set("X-RateLimit-Limit", strconv.Itoa(maxPerUser))
				w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(maxPerUser-userInfo.requestCount))
				w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(userInfo.windowStart.Add(window).Unix(), 10))
			} else {
				// Set primary headers to IP limits
				w.Header().Set("X-RateLimit-Limit", strconv.Itoa(maxPerIP))
				w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(maxPerIP-ipInfo.requestCount))
				w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(ipInfo.windowStart.Add(window).Unix(), 10))
			}

			mu.Unlock()
			next.ServeHTTP(w, r)
		})
	}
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

// agentKey counts an agent's requests against who its token was made for, so a
// member's cannot use up what the account's owner may send. Read unasked: the
// limiter never asks an add-on, and a removed member's stays their own.
func agentKey(tokenSvc auth.TokenService, token string) string {
	claims, err := tokenSvc.AgentClaimsUnasked(token)
	if err != nil {
		return ""
	}
	if who := cmp.Or(claims.Member, claims.Subject); who != "" {
		return "user:" + who
	}
	return ""
}
