// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package requestbody bounds reads on public routes that bypass Fiber.
package requestbody

import (
	"errors"
	"io"
	"net/http"
	"os"
	"time"
)

// Match Fiber and the MCP transport, including reads before either sees a request.
const limit = 4 << 20

// drainLimit is how much of a refused body is read and thrown away.
const drainLimit = 32 << 20

// bodyWait covers the upload and any discard, never the MCP response stream.
var bodyWait = 30 * time.Second

// tooLarge may be all an agent sees, so it names the limit and what to do.
const tooLarge = "request body is over the 4 MiB limit for one call, base64 included: send less at once, such as smaller or fewer files"

// tooSlow answers a body still arriving when bodyWait ran out.
const tooSlow = "request body did not arrive within the 30 second limit: send less at once, such as smaller or fewer files"

// Read returns the complete body or answers the request and returns false.
// A partial body must never be verified or dispatched.
func Read(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(bodyWait))
	declared := r.ContentLength > limit
	if !declared {
		body, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
		if errors.Is(err, os.ErrDeadlineExceeded) {
			http.Error(w, tooSlow, http.StatusRequestTimeout)
			return nil, false
		}
		if err != nil {
			http.Error(w, "failed to read body", http.StatusBadRequest)
			return nil, false
		}
		if len(body) <= limit {
			_ = controller.SetReadDeadline(time.Time{})
			return body, true
		}
	}
	// Many clients read no answer until they have sent everything, and see a
	// broken pipe instead of this one, so take the rest and keep none of it. A
	// client still waiting to be told to send is answered at once.
	if !declared || r.Header.Get("Expect") == "" {
		_, _ = io.CopyN(io.Discard, r.Body, drainLimit)
	}
	http.Error(w, tooLarge, http.StatusRequestEntityTooLarge)
	return nil, false
}
