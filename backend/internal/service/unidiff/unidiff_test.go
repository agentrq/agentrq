// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package unidiff

import (
	"fmt"
	"strings"
	"testing"
)

func ptr(s string) *string { return &s }

func numbered(from, to int) string {
	var b strings.Builder
	for i := from; i <= to; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	return b.String()
}

func TestUnified(t *testing.T) {
	cases := []struct {
		name           string
		old            *string
		new            string
		want           string
		added, removed int
	}{
		{name: "equal texts make no diff", old: ptr("a\nb\n"), new: "a\nb\n"},
		{
			name: "a new file is all added", old: nil, new: "a\nb\n",
			want:  "--- /dev/null\n+++ f.go\n@@ -0,0 +1,2 @@\n+a\n+b\n",
			added: 2,
		},
		{
			name: "an emptied file is all removed", old: ptr("a\n"), new: "",
			want:    "--- f.go\n+++ f.go\n@@ -1 +0,0 @@\n-a\n",
			removed: 1,
		},
		{
			name: "one changed line keeps three lines of context", old: ptr(numbered(1, 9)),
			new:   strings.Replace(numbered(1, 9), "line 5\n", "LINE 5\n", 1),
			want:  "--- f.go\n+++ f.go\n@@ -2,7 +2,7 @@\n line 2\n line 3\n line 4\n-line 5\n+LINE 5\n line 6\n line 7\n line 8\n",
			added: 1, removed: 1,
		},
		{
			name: "changes far apart are two hunks", old: ptr(numbered(1, 20)),
			new: strings.NewReplacer("line 2\n", "two\n", "line 18\n", "").Replace(numbered(1, 20)),
			want: "--- f.go\n+++ f.go\n@@ -1,5 +1,5 @@\n line 1\n-line 2\n+two\n line 3\n line 4\n line 5\n" +
				"@@ -15,6 +15,5 @@\n line 15\n line 16\n line 17\n-line 18\n line 19\n line 20\n",
			added: 1, removed: 2,
		},
		{
			name: "changes close together share a hunk", old: ptr("a\nb\nc\nd\ne\n"), new: "a\nB\nc\nD\ne\n",
			want:  "--- f.go\n+++ f.go\n@@ -1,5 +1,5 @@\n a\n-b\n+B\n c\n-d\n+D\n e\n",
			added: 2, removed: 2,
		},
		{
			name: "an insertion between kept lines", old: ptr("a\nc\n"), new: "a\nb\nc\n",
			want:  "--- f.go\n+++ f.go\n@@ -1,2 +1,3 @@\n a\n+b\n c\n",
			added: 1,
		},
		{
			name: "the shortest edit, not a whole replacement", old: ptr("x\na\nb\nc\ny\n"), new: "z\na\nb\nc\nw\n",
			want:  "--- f.go\n+++ f.go\n@@ -1,5 +1,5 @@\n-x\n+z\n a\n b\n c\n-y\n+w\n",
			added: 2, removed: 2,
		},
		{
			name: "moved lines", old: ptr("a\nb\nc\n"), new: "c\na\nb\n",
			want:  "--- f.go\n+++ f.go\n@@ -1,3 +1,3 @@\n+c\n a\n b\n-c\n",
			added: 1, removed: 1,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			diff, added, removed := Unified("f.go", c.old, c.new)
			if diff != c.want || added != c.added || removed != c.removed {
				t.Fatalf("got +%d -%d\n%s\nwant +%d -%d\n%s", added, removed, diff, c.added, c.removed, c.want)
			}
		})
	}
}

func TestUnified_PastTheEditLimitTheMiddleIsReplacedWhole(t *testing.T) {
	defer func(n int) { maxEdits = n }(maxEdits)
	maxEdits = 2
	diff, added, removed := Unified("f.go", ptr("k\na\nb\nc\nk\n"), "k\nx\nb\ny\nk\n")
	want := "--- f.go\n+++ f.go\n@@ -1,5 +1,5 @@\n k\n-a\n-b\n-c\n+x\n+b\n+y\n k\n"
	if diff != want || added != 3 || removed != 3 {
		t.Fatalf("got +%d -%d\n%s\nwant +3 -3\n%s", added, removed, diff, want)
	}
}
