// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package unidiff writes the unified diff of a file's old and new text, line
// by line, with three lines of context around each change.
package unidiff

import (
	"fmt"
	"strings"
)

// context is how many unchanged lines a hunk shows around a change.
const context = 3

// maxEdits bounds the search for the shortest edit: past it, the changed
// middle of the file is shown as removed whole and added whole, which is
// still a correct diff, only a longer one.
var maxEdits = 1000

// Unified is the diff of a file from old to new text, headed by its path, and
// how many lines it adds and removes. A nil old is a new file. Equal texts
// make no diff.
func Unified(path string, old *string, new string) (diff string, added, removed int) {
	from := "/dev/null"
	var a []string
	if old != nil {
		from, a = path, lines(*old)
	}
	b := lines(new)
	ops := script(a, b)
	var out strings.Builder
	for _, h := range hunks(ops) {
		if out.Len() == 0 {
			fmt.Fprintf(&out, "--- %s\n+++ %s\n", from, path)
		}
		out.WriteString(h)
	}
	for _, o := range ops {
		switch o.kind {
		case '+':
			added++
		case '-':
			removed++
		}
	}
	return out.String(), added, removed
}

// lines splits text into lines without their endings; a final line ending
// starts no extra empty line.
func lines(text string) []string {
	if text == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(text, "\n"), "\n")
}

// op is one line of the edit script: ' ' kept, '-' removed, '+' added, with
// its line number in the old text (for ' ' and '-') or the new (for '+').
type op struct {
	kind     byte
	line     string
	old, new int // 0-based positions this op starts at in each text
}

// script is the edit script from a to b: the equal head and tail as they are,
// and between them the shortest edit, or a whole replacement past maxEdits.
func script(a, b []string) []op {
	head := 0
	for head < len(a) && head < len(b) && a[head] == b[head] {
		head++
	}
	tail := 0
	for tail < len(a)-head && tail < len(b)-head && a[len(a)-1-tail] == b[len(b)-1-tail] {
		tail++
	}
	ops := make([]op, 0, len(a)+len(b)-head-tail)
	for i := 0; i < head; i++ {
		ops = append(ops, op{' ', a[i], i, i})
	}
	ma, mb := a[head:len(a)-tail], b[head:len(b)-tail]
	middle, ok := myers(ma, mb)
	if !ok {
		middle = middle[:0]
		for i, l := range ma {
			middle = append(middle, op{'-', l, i, 0})
		}
		for j, l := range mb {
			middle = append(middle, op{'+', l, len(ma), j})
		}
	}
	for _, o := range middle {
		o.old += head
		o.new += head
		ops = append(ops, o)
	}
	for i := 0; i < tail; i++ {
		ops = append(ops, op{' ', a[len(a)-tail+i], len(a) - tail + i, len(b) - tail + i})
	}
	return ops
}

// myers is the shortest edit script from a to b, by Myers' O(ND) search;
// false when it takes more than maxEdits edits.
func myers(a, b []string) ([]op, bool) {
	n, m := len(a), len(b)
	limit := min(n+m, maxEdits)
	// v[k+off] is the furthest x reached on diagonal k; trace keeps, for each
	// d, v over k in [-d-1, d+1] as it was before step d.
	off := limit + 1
	v := make([]int, 2*limit+3)
	var trace [][]int
	for d := 0; d <= limit; d++ {
		trace = append(trace, append([]int(nil), v[off-d-1:off+d+2]...))
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[off+k-1] < v[off+k+1]) {
				x = v[off+k+1]
			} else {
				x = v[off+k-1] + 1
			}
			y := x - k
			for x < n && y < m && a[x] == b[y] {
				x++
				y++
			}
			v[off+k] = x
			if x >= n && y >= m {
				return backtrack(a, b, trace), true
			}
		}
	}
	return nil, false
}

// backtrack walks trace from the end of both texts back to their start,
// collecting the edit script.
func backtrack(a, b []string, trace [][]int) []op {
	var rev []op
	x, y := len(a), len(b)
	for d := len(trace) - 1; d >= 0; d-- {
		v := trace[d] // v[k+d+1] is diagonal k
		k := x - y
		prevK := k - 1
		if k == -d || (k != d && v[k-1+d+1] < v[k+1+d+1]) {
			prevK = k + 1
		}
		prevX := v[prevK+d+1]
		prevY := prevX - prevK
		for x > prevX && y > prevY {
			x--
			y--
			rev = append(rev, op{' ', a[x], x, y})
		}
		if d == 0 {
			break
		}
		if x == prevX {
			y--
			rev = append(rev, op{'+', b[y], x, y})
		} else {
			x--
			rev = append(rev, op{'-', a[x], x, y})
		}
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev
}

// hunks groups the changes of ops, each with up to context kept lines around
// it; changes closer than twice that share a hunk.
func hunks(ops []op) []string {
	var out []string
	for i := 0; i < len(ops); {
		if ops[i].kind == ' ' {
			i++
			continue
		}
		start := max(i-context, 0)
		end := i // one past the last change in this hunk
		for j := i; j < len(ops); j++ {
			if ops[j].kind == ' ' {
				continue
			}
			if j-end > 2*context {
				break
			}
			end = j + 1
		}
		stop := min(end+context, len(ops))
		out = append(out, hunk(ops[start:stop]))
		i = stop
	}
	return out
}

// hunk writes one hunk: its header, then its lines.
func hunk(ops []op) string {
	var oldLen, newLen int
	var body strings.Builder
	for _, o := range ops {
		body.WriteByte(o.kind)
		body.WriteString(o.line)
		body.WriteByte('\n')
		if o.kind != '+' {
			oldLen++
		}
		if o.kind != '-' {
			newLen++
		}
	}
	return fmt.Sprintf("@@ -%s +%s @@\n", span(ops[0].old, oldLen), span(ops[0].new, newLen)) + body.String()
}

// span is a hunk header's range: the first line, counted from 1, and how many
// lines; an empty range names the line before it.
func span(start, n int) string {
	if n == 0 {
		return fmt.Sprintf("%d,0", start)
	}
	if n == 1 {
		return fmt.Sprintf("%d", start+1)
	}
	return fmt.Sprintf("%d,%d", start+1, n)
}
