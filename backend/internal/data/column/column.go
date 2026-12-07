// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package column fits a value the server only records into its varchar
// column. Postgres counts a varchar(N) in characters and refuses a longer
// value or invalid UTF-8; SQLite takes both, so tests never see the refusal.
package column

import (
	"strings"
	"unicode/utf8"
)

// Fit is s, invalid bytes replaced, cut to at most n characters. Only for a
// value whose loss would cost more than its end: never an id or a key, which
// a cut makes wrong rather than short.
func Fit(s string, n int) string {
	s = strings.ToValidUTF8(s, "�")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	cut, i := 0, 0
	for i = range s {
		if cut == n {
			break
		}
		cut++
	}
	return s[:i]
}
