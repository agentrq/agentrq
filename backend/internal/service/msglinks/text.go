// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package msglinks

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// JavaScript's idea of characters, which marked's regular expressions use: a
// Go version of `\s`, `.`, `trim()` and the Unicode classes it names.

// isSpace is JavaScript's `\s`.
func isSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return r >= 0x2000 && r <= 0x200a
}

// isLineEnd is a character JavaScript's `.` does not match (`\r` is gone by
// the time anything is matched).
func isLineEnd(r rune) bool {
	return r == '\n' || r == 0x2028 || r == 0x2029
}

// isPunct is `[\p{P}\p{S}]`.
func isPunct(r rune) bool {
	return unicode.IsPunct(r) || unicode.IsSymbol(r)
}

// isAlnum is `[\p{L}\p{N}]`.
func isAlnum(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r)
}

func runeAt(s string, i int) (rune, int) {
	if i >= len(s) {
		return utf8.RuneError, 0
	}
	if s[i] < utf8.RuneSelf {
		return rune(s[i]), 1
	}
	return utf8.DecodeRuneInString(s[i:])
}

// spaceAt is `\s` at i, and how many bytes it takes.
func spaceAt(s string, i int) int {
	r, n := runeAt(s, i)
	if n > 0 && isSpace(r) {
		return n
	}
	return 0
}

// skipSpace is `\s*` from i.
func skipSpace(s string, i int) int {
	for i < len(s) {
		n := spaceAt(s, i)
		if n == 0 {
			break
		}
		i += n
	}
	return i
}

// dotEnd is where `.*` from i stops.
func dotEnd(s string, i int) int {
	for i < len(s) {
		r, n := runeAt(s, i)
		if isLineEnd(r) {
			return i
		}
		i += n
	}
	return i
}

// lineEnd is the index of the next newline from i, or the end.
func lineEnd(s string, i int) int {
	if j := strings.IndexByte(s[i:], '\n'); j >= 0 {
		return i + j
	}
	return len(s)
}

func jsTrim(s string) string { return jsTrimStart(jsTrimEnd(s)) }

func jsTrimEnd(s string) string {
	return strings.TrimRightFunc(s, isSpace)
}

func jsTrimStart(s string) string {
	return strings.TrimLeftFunc(s, isSpace)
}

// isBlank is `!s.trim()`.
func isBlank(s string) bool { return jsTrim(s) == "" }

// rtrim cuts every trailing c, as marked's helper does.
func rtrim(s string, c byte) string {
	i := len(s)
	for i > 0 && s[i-1] == c {
		i--
	}
	return s[:i]
}

// countByte is how many c there are from i.
func countByte(s string, i int, c byte) int {
	n := 0
	for i+n < len(s) && s[i+n] == c {
		n++
	}
	return n
}

// spacesUpTo skips at most max spaces from i.
func spacesUpTo(s string, i, max int) int {
	for n := 0; n < max && i < len(s) && s[i] == ' '; n++ {
		i++
	}
	return i
}

// skipBytes skips every byte in set from i.
func skipBytes(s string, i int, set string) int {
	for i < len(s) && strings.IndexByte(set, s[i]) >= 0 {
		i++
	}
	return i
}

// loneSurrogate stands for the low half of a character JavaScript's slice cut
// in two: like that half, it is one code unit and in none of the classes.
const loneSurrogate = "\ue000"

// unitIndex is the byte index n UTF-16 code units into s, and whether that
// falls inside a character JavaScript stores as two units: then the index is
// after it.
func unitIndex(s string, n int) (int, bool) {
	i := 0
	for n > 0 && i < len(s) {
		r, size := runeAt(s, i)
		if r > 0xffff {
			n -= 2
		} else {
			n--
		}
		i += size
	}
	return i, n < 0
}

// sliceUnits is JavaScript's `s.slice(n)`: n counts UTF-16 code units.
func sliceUnits(s string, n int) string {
	i, split := unitIndex(s, n)
	if split {
		return loneSurrogate + s[i:]
	}
	return s[i:]
}

// firstNonSpace is `s.search(/[^ ]/)`, in UTF-16 code units; only spaces come
// before it, so it is the byte index too.
func firstNonSpace(s string) int {
	for i := 0; i < len(s); i++ {
		if s[i] != ' ' {
			return i
		}
	}
	return -1
}

// expandTabs turns tabs into spaces up to the next stop of 4, counting
// columns from indent.
func expandTabs(line string, indent int) string {
	if !strings.Contains(line, "\t") {
		return line
	}
	var b strings.Builder
	col := indent
	for _, r := range line {
		if r == '\t' {
			added := 4 - col%4
			b.WriteString(strings.Repeat(" ", added))
			col += added
		} else {
			b.WriteRune(r)
			col++
		}
	}
	return b.String()
}

// collapseSpace is `.replace(/\s+/g, ' ')`.
func collapseSpace(s string) string {
	var b strings.Builder
	inSpace := false
	for _, r := range s {
		if isSpace(r) {
			if !inSpace {
				b.WriteByte(' ')
			}
			inSpace = true
			continue
		}
		inSpace = false
		b.WriteRune(r)
	}
	return b.String()
}

// unescapePunct is `.replace(/\\([\p{P}\p{S}])/gu, '$1')`.
func unescapePunct(s string) string {
	if !strings.Contains(s, "\\") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == '\\' {
			if r, n := runeAt(s, i+1); n > 0 && isPunct(r) {
				b.WriteString(s[i+1 : i+1+n])
				i += 1 + n
				continue
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func isASCIIAlpha(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }

func isASCIIDigit(c byte) bool { return c >= '0' && c <= '9' }

func isASCIIAlnum(c byte) bool { return isASCIIAlpha(c) || isASCIIDigit(c) }
