// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package health answers the liveness and readiness probes a load balancer or
// an orchestrator sends to each instance.
package health

import (
	"context"
	"net/http"
	"sync/atomic"
	"time"

	zlog "github.com/rs/zerolog/log"
)

const (
	LivePath  = "/healthz"
	ReadyPath = "/readyz"

	// pingTimeout keeps a hung database from holding a probe past the
	// orchestrator's own timeout, which would read as a dead instance.
	pingTimeout = 2 * time.Second
)

// watchInterval is how often WatchDatabase asks. A test may shorten it.
var watchInterval = 10 * time.Second

// Handler serves LivePath and ReadyPath.
//
// Liveness checks nothing but the process: restarting an instance because its
// database is slow only adds load to the database. Readiness pings the
// database, fails while the instance waits for it (WaitWhile), and fails from
// the moment shutdown starts, so traffic moves to the other instances while
// this one drains.
type Handler struct {
	ping     func(ctx context.Context) error
	waiting  func() bool
	draining atomic.Bool
	missed   atomic.Bool
}

func New(ping func(ctx context.Context) error) *Handler {
	return &Handler{ping: ping}
}

// WaitWhile makes readiness fail, saying the instance waits for its database,
// while waiting reports true. Call it before the handler serves.
func (h *Handler) WaitWhile(waiting func() bool) {
	h.waiting = waiting
}

// Away reports whether the database WatchDatabase last asked did not answer.
func (h *Handler) Away() bool { return h.missed.Load() }

// WatchDatabase asks for the database until ctx ends, and calls away each time
// it is not there, from the second time in a row on: one slow answer is none.
func (h *Handler) WatchDatabase(ctx context.Context, away func()) {
	ticker := time.NewTicker(watchInterval)
	defer ticker.Stop()
	for missed := 0; ; {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		up := h.reachable(ctx)
		h.missed.Store(!up)
		if up {
			missed = 0
		} else if missed++; missed > 1 && ctx.Err() == nil {
			away()
		}
	}
}

// reachable reports whether the database answers, and may be used.
func (h *Handler) reachable(ctx context.Context) bool {
	if h.waiting != nil && h.waiting() {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, pingTimeout)
	defer cancel()
	return h.ping(ctx) == nil
}

// Drain makes every readiness probe from now on fail.
func (h *Handler) Drain() {
	h.draining.Store(true)
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.Path == ReadyPath {
		if h.draining.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("draining"))
			return
		}
		if h.waiting != nil && h.waiting() {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("waiting for database"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), pingTimeout)
		defer cancel()
		if err := h.ping(ctx); err != nil {
			// The reason stays in the log: the probe is unauthenticated.
			zlog.Warn().Err(err).Msg("readiness: database unavailable")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("unavailable"))
			return
		}
	}
	_, _ = w.Write([]byte("ok"))
}
