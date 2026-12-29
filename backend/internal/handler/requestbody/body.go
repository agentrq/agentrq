// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package requestbody bounds reads on public routes that bypass Fiber.
package requestbody

import (
	"errors"
	"io"
	"net/http"
)

// Match Fiber and the MCP transport, including reads before either sees a request.
const limit = 4 << 20

// Read returns the complete body or answers the request and returns false.
// A partial body must never be verified or dispatched.
func Read(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	if r.ContentLength > limit {
		http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		return nil, false
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "failed to read body", http.StatusBadRequest)
		}
		return nil, false
	}
	return body, true
}
