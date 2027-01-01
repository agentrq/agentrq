// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package ddos

import (
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/callingagent"
	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/clientip"
	zlog "github.com/rs/zerolog/log"
)

type ipInfo struct {
	requestCount int
	windowStart  time.Time
	blockedUntil time.Time
}

func New(enabled bool, maxRequestsPerSecond int, blockDuration time.Duration) func(http.Handler) http.Handler {
	if !enabled {
		return func(next http.Handler) http.Handler {
			return next
		}
	}

	zlog.Info().
		Int("maxRequestsPerSecond", maxRequestsPerSecond).
		Str("blockDuration", blockDuration.String()).
		Msg("[middleware/ddos] enabled")

	var mu sync.Mutex
	clients := make(map[string]*ipInfo)

	// Clean up old entries periodically to prevent memory leaks
	go func() {
		ticker := time.NewTicker(10 * time.Minute)
		for range ticker.C {
			mu.Lock()
			now := time.Now()
			for ip, info := range clients {
				if now.After(info.blockedUntil) && now.Sub(info.windowStart) > time.Minute {
					delete(clients, ip)
				}
			}
			mu.Unlock()
		}
	}()

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// The rate limiter counts agents, each on its own: many share an
			// address, and may all start in the same second.
			if _, ok := callingagent.Of(r); ok {
				next.ServeHTTP(w, r)
				return
			}

			ip := clientip.FromRequest(r)

			now := time.Now()

			mu.Lock()
			info, exists := clients[ip]
			if !exists {
				info = &ipInfo{
					requestCount: 0,
					windowStart:  now,
				}
				clients[ip] = info
			}

			// Check if currently blocked
			if now.Before(info.blockedUntil) {
				mu.Unlock()
				zlog.Warn().Str("ip", ip).Msg("[middleware/ddos] blocked request intercepted")
				w.Header().Set("Retry-After", retryAfter(info.blockedUntil.Sub(now)))
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusTooManyRequests)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"error": map[string]any{
						"message": "too many requests, you are temporarily blocked",
						"code":    http.StatusTooManyRequests,
					},
				})
				return
			}

			// Reset window if more than 1 second has passed
			if now.Sub(info.windowStart) >= time.Second {
				info.requestCount = 0
				info.windowStart = now
			}

			info.requestCount++
			if info.requestCount > maxRequestsPerSecond {
				info.blockedUntil = now.Add(blockDuration)
				mu.Unlock()
				zlog.Warn().
					Str("ip", ip).
					Int("requestCount", info.requestCount).
					Msg("[middleware/ddos] IP blocked due to exceeding request rate limit")
				w.Header().Set("Retry-After", retryAfter(blockDuration))
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusTooManyRequests)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"error": map[string]any{
						"message": "too many requests, you are temporarily blocked",
						"code":    http.StatusTooManyRequests,
					},
				})
				return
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
