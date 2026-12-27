// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package server

import (
	"net/http"
	"strings"
)

const errPathTwoWays = `Bad request: send a path without "." or ".." segments and without "#", and not with CONNECT`

// readsOneWay is whether every reader of r's path reads the same one. Fiber
// resolves "." and ".." segments, percent-encoded ones too, and ends a path at
// a "#"; net/http and what reads the path ahead of Fiber do neither. No client
// sends such a path, so it is refused rather than rewritten.
func readsOneWay(r *http.Request) bool {
	// Nothing here takes a CONNECT, whose path is not read as another's is.
	if r.Method == http.MethodConnect {
		return false
	}
	if target, _, _ := strings.Cut(r.RequestURI, "?"); strings.Contains(target, "#") {
		return false
	}
	// Decoded, so "%2e" counts, and so does a segment an encoded slash ends.
	for _, segment := range strings.Split(r.URL.Path, "/") {
		if segment == "." || segment == ".." {
			return false
		}
	}
	return true
}
