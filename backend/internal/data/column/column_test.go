// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package column

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestFit(t *testing.T) {
	cases := []struct {
		name, in string
		n        int
		want     string
	}{
		{"short", "abc", 5, "abc"},
		{"exact", "abcde", 5, "abcde"},
		{"ascii cut", "abcdef", 5, "abcde"},
		{"characters, not bytes", strings.Repeat("日", 6), 5, strings.Repeat("日", 5)},
		{"multi-byte fits", strings.Repeat("ç", 5), 5, strings.Repeat("ç", 5)},
		{"invalid bytes", "a\xffb", 5, "a�b"},
		{"zero", "abc", 0, ""},
	}
	for _, c := range cases {
		got := Fit(c.in, c.n)
		if got != c.want {
			t.Errorf("%s: Fit(%q, %d) = %q, want %q", c.name, c.in, c.n, got, c.want)
		}
		if !utf8.ValidString(got) {
			t.Errorf("%s: %q is not valid UTF-8", c.name, got)
		}
	}
}
