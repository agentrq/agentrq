// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package server

import "strings"

// tokenPaths are the paths whose next segment is a credential: a secret
// request's single-use token, in its page's link and in its API route.
var tokenPaths = []string{"/secrets/request/", "/secret-requests/"}

// RedactPath is a request path fit for a log line: the segment after a
// token path reads ":token".
func RedactPath(path string) string {
	for _, p := range tokenPaths {
		i := strings.Index(path, p)
		if i < 0 {
			continue
		}
		start := i + len(p)
		end := strings.IndexByte(path[start:], '/')
		if end < 0 {
			end = len(path) - start
		}
		if end == 0 {
			continue
		}
		path = path[:start] + ":token" + path[start+end:]
	}
	return path
}
