// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package leasegate refuses, in cluster mode, every request while this
// instance's node number lease is lapsed: it may then mint no id and read or
// write nothing.
package leasegate

import (
	"net/http"
	"slices"
	"strings"

	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
)

// Message is what a refused request is told.
const Message = "The server is waiting for its database and is not taking changes. Try again shortly."

// retryAfter is the seconds a refused client is asked to wait.
const retryAfter = "5"

// New answers every request 503 while lapsed reports true, a browser opening
// a page with Message as text and any other with it as the API's error.
// The open paths pass: they read nothing from the database. The health
// probes are answered before the router, and never reach this.
func New(lapsed func() bool, open ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if slices.Contains(open, r.URL.Path) || !lapsed() {
				next.ServeHTTP(w, r)
				return
			}
			contentType, body := "application/json", mapper.FromWaitingMessageToHTTPResponse(Message)
			if strings.Contains(r.Header.Get("Accept"), "text/html") {
				contentType, body = "text/plain; charset=utf-8", []byte(Message)
			}
			w.Header().Set("Content-Type", contentType)
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Retry-After", retryAfter)
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write(body)
		})
	}
}
