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
			for client, info := range clients {
				if now.After(info.blockedUntil) && now.Sub(info.windowStart) > time.Minute {
					delete(clients, client)
				}
			}
			mu.Unlock()
		}
	}()

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			client, kind, what, blocked := clientip.FromRequest(r), "ip", "IP", says("too many requests, you are temporarily blocked")
			// Each agent on its own: many share an address, and may all start
			// in the same second.
			if agent, ok := callingagent.Of(r); ok {
				client, kind, what = agent.Key(), "agent", "agent"
				blocked = func(wait string) string { return callingagent.Refusal("this agent", wait) }
			}

			now := time.Now()

			mu.Lock()
			info, exists := clients[client]
			if !exists {
				info = &ipInfo{
					requestCount: 0,
					windowStart:  now,
				}
				clients[client] = info
			}

			// Check if currently blocked
			if now.Before(info.blockedUntil) {
				mu.Unlock()
				zlog.Warn().Str(kind, client).Msg("[middleware/ddos] blocked request intercepted")
				refuse(w, retryAfter(info.blockedUntil.Sub(now)), blocked)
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
					Str(kind, client).
					Int("requestCount", info.requestCount).
					Msg("[middleware/ddos] " + what + " blocked due to exceeding request rate limit")
				refuse(w, retryAfter(blockDuration), blocked)
				return
			}

			mu.Unlock()
			next.ServeHTTP(w, r)
		})
	}
}

func says(text string) func(string) string {
	return func(string) string { return text }
}

// refuse answers with message, which is given how long to wait in seconds.
func refuse(w http.ResponseWriter, wait string, message func(wait string) string) {
	w.Header().Set("Retry-After", wait)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusTooManyRequests)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{
			"message": message(wait),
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
