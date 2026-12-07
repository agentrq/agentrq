// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package msglinks

import "strings"

// Inline links and reference links, as marked's `link` and `reflink`
// tokenizers read them.

// matchLabel reads a link's text from i, just after its `[`, as marked's
// `_inlineLabel` does: it stops at the first `]` outside nested brackets and
// code, and gives rest that `]`. A run of two or more backticks just before a
// `]` may close the text instead of opening code; those are tried last,
// latest first, as the regular expression backtracks to them.
func matchLabel(s string, i int, rest func(int) (int, bool)) (int, int, bool) {
	var fallbacks []int
	for {
		if i < len(s) && s[i] == ']' {
			if end, ok := rest(i); ok {
				return i, end, true
			}
			break
		}
		if i >= len(s) {
			break
		}
		switch s[i] {
		case '[':
			i = bracketGroup(s, i)
		case '\\':
			if i+1 == len(s) {
				i = -1
				break
			}
			_, n := runeAt(s, i+1)
			i += 1 + n
		case '`':
			run := countByte(s, i, '`')
			after := i + run
			closesLabel := run >= 2 && after < len(s) && s[after] == ']'
			if c := strings.IndexByte(s[after:], '`'); c >= 0 {
				if closesLabel {
					fallbacks = append(fallbacks, after)
				}
				i = after + c + countByte(s, after+c, '`')
			} else if closesLabel {
				i = after
			} else {
				i = -1
			}
		default:
			_, n := runeAt(s, i)
			i += n
		}
		if i < 0 {
			break
		}
	}
	for k := len(fallbacks) - 1; k >= 0; k-- {
		if end, ok := rest(fallbacks[k]); ok {
			return fallbacks[k], end, true
		}
	}
	return 0, 0, false
}

// bracketGroup is a bracketed part of a link's text, which may hold one more
// level of brackets: the index after it, or -1.
func bracketGroup(s string, i int) int {
	depth := 0
	for j := i + 1; j < len(s); {
		switch s[j] {
		case ']':
			if depth == 0 {
				return j + 1
			}
			depth--
			j++
		case '[':
			if depth == 1 {
				return -1
			}
			depth++
			j++
		case '\\':
			if j+1 == len(s) {
				return -1
			}
			_, n := runeAt(s, j+1)
			j += 1 + n
		default:
			_, n := runeAt(s, j)
			j += n
		}
	}
	return -1
}

// closeParenAt is `\s*\)` at i: the index after the `)`, or -1.
func closeParenAt(s string, i int) int {
	if j := skipSpace(s, i); j < len(s) && s[j] == ')' {
		return j + 1
	}
	return -1
}

// titleRest is an inline link's optional title and its closing `)`, at i.
func titleRest(s string, i int) (int, bool) {
	t := -1
	if i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		t = skipBytes(s, i, " \t")
		if t < len(s) && s[t] == '\n' {
			t = skipBytes(s, t+1, " \t")
		}
	} else if i < len(s) && s[i] == '\n' {
		t = skipBytes(s, i+1, " \t")
	}
	if t >= 0 && t < len(s) {
		for _, e := range titleEnds(s, t, false) {
			if end := closeParenAt(s, e); end >= 0 {
				return end, true
			}
		}
	}
	end := closeParenAt(s, i)
	return end, end >= 0
}

// linkDestination is `\(\s*(href)(?:…(title))?\s*\)` after the label's `]` at
// k: the link's end and its href as written. It charges how far it looked.
func (l *lexer) linkDestination(s string, k int) (int, string, bool) {
	if k+1 >= len(s) || s[k+1] != '(' {
		return 0, "", false
	}
	p := skipSpace(s, k+2)
	if p < len(s) && s[p] == '<' {
		if j := angleEnd(s, p); j >= 0 {
			if end, ok := titleRest(s, j); ok {
				return end, s[p:j], true
			}
		}
	}
	r := p
	for r < len(s) && s[r] != ' ' && s[r] != '\t' && s[r] != '\n' && s[r] >= 0x20 {
		r++
	}
	// The scan and the walk back each reach r; a link that is not one, such as
	// each `[a](` of many, is looked for again from the next bracket.
	l.work += 2 * (r - p)
	if r > p {
		if end, ok := titleRest(s, r); ok {
			return end, s[p:r], true
		}
		// Shorter, the href must be followed by `\s*\)`: walk back from the end.
		closeAt := closeParenAt(s, r)
		for q := r; q > p; {
			ch, n := lastRune(s[:q])
			q -= n
			switch {
			case ch == ')':
				closeAt = q + 1
			case !isSpace(ch):
				closeAt = -1
			}
			if closeAt >= 0 && q > p {
				return closeAt, s[p:q], true
			}
		}
	}
	if p < len(s) && s[p] == ')' {
		return p + 1, "", true
	}
	return 0, "", false
}

// angleEnd is `<(?:\\.|[^\n<>\\])+>` at p: the index after the `>`, or -1.
func angleEnd(s string, p int) int {
	for j := p + 1; j < len(s); {
		switch c := s[j]; c {
		case '>':
			if j == p+1 {
				return -1
			}
			return j + 1
		case '\n', '<':
			return -1
		case '\\':
			r, n := runeAt(s, j+1)
			if n == 0 || isLineEnd(r) {
				return -1
			}
			j += 1 + n
		default:
			_, n := runeAt(s, j)
			j += n
		}
	}
	return -1
}

// findClosingParen is marked's findClosingBracket for `()`.
func findClosingParen(s string) int {
	if !strings.Contains(s, ")") {
		return -1
	}
	level := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '(':
			level++
		case ')':
			level--
			if level < 0 {
				return i
			}
		}
	}
	if level > 0 {
		return -2
	}
	return -1
}

// utf16Len is a string's JavaScript length.
func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		n++
		if r > 0xffff {
			n++
		}
	}
	return n
}

// prefixUnits is `s.substring(0, n)` with n in UTF-16 code units.
func prefixUnits(s string, n int) string {
	i, _ := unitIndex(s, n)
	return s[:i]
}

func (l *lexer) link(s string) (int, []string, bool) {
	i, image := 0, false
	if strings.HasPrefix(s, "![") {
		i, image = 1, true
	}
	if i >= len(s) || s[i] != '[' || l.work > l.budget {
		return 0, nil, false
	}
	href := ""
	k, end, ok := matchLabel(s, i+1, func(k int) (int, bool) {
		end, h, ok := l.linkDestination(s, k)
		href = h
		return end, ok
	})
	if !ok {
		return 0, nil, false
	}
	label, raw := s[i+1:k], s[:end]
	if trimmed := jsTrim(href); strings.HasPrefix(trimmed, "<") {
		// The closing bracket must be there, and not escaped.
		if !strings.HasSuffix(trimmed, ">") || (len(trimmed)-len(rtrim(trimmed[:len(trimmed)-1], '\\')))%2 == 0 {
			return 0, nil, false
		}
	} else {
		lp := findClosingParen(href)
		if lp == -2 {
			return 0, nil, false
		}
		if lp > -1 {
			start := 4
			if image {
				start = 5
			}
			raw = jsTrim(prefixUnits(raw, start+utf16Len(label)+utf16Len(href[:lp])))
			href = href[:lp]
		}
	}
	href = jsTrim(href)
	if strings.HasPrefix(href, "<") {
		href = href[1:max(len(href)-1, 1)]
	}
	links, ok := l.outputLink(label, unescapePunct(href), image)
	if !ok {
		return 0, nil, false
	}
	return len(raw), links, true
}

// refEnd is `\[(ref)\]` right after a label's `]` at k.
func refEnd(s string, k int) (int, bool) {
	if k+1 < len(s) && s[k+1] == '[' {
		if r, ok := blockLabelEnd(s, k+2); ok {
			return r + 1, true
		}
	}
	return 0, false
}

// reflinkAt is `!?\[(label)\]\[(ref)\]` or `!?\[(ref)\](?:\[\])?` at the
// start of s: its length, its text and its reference.
func reflinkAt(s string) (int, string, string, bool) {
	i := 0
	if strings.HasPrefix(s, "![") {
		i = 1
	}
	if i >= len(s) || s[i] != '[' {
		return 0, "", "", false
	}
	if k, end, ok := matchLabel(s, i+1, func(k int) (int, bool) { return refEnd(s, k) }); ok {
		return end, s[i+1 : k], s[k+2 : end-1], true
	}
	r, ok := blockLabelEnd(s, i+1)
	if !ok {
		return 0, "", "", false
	}
	end := r + 1
	if strings.HasPrefix(s[end:], "[]") {
		end += 2
	}
	return end, s[i+1 : r], s[i+1 : r], true
}

func (l *lexer) reflink(s string) (int, []string, bool) {
	end, label, ref, ok := reflinkAt(s)
	if !ok {
		return 0, nil, false
	}
	href, found := l.defs[strings.ToLower(collapseSpace(ref))]
	if !found {
		return 1, nil, true
	}
	links, ok := l.outputLink(label, href, s[0] == '!')
	if !ok {
		return 0, nil, false
	}
	return end, links, true
}

var unescapeBrackets = strings.NewReplacer(`\[`, "[", `\]`, "]")

// outputLink lexes a link's text with bare URLs off. A link whose text holds
// another link is not one, and the inner link is kept instead.
func (l *lexer) outputLink(label, href string, image bool) ([]string, bool) {
	text := unescapeBrackets.Replace(label)
	l.inLink = true
	outer := l.linkEmitted
	l.linkEmitted = false
	inner := l.inlineTokens(text)
	hasLink := l.linkEmitted
	l.linkEmitted = outer
	l.inLink = false
	if image {
		return inner, true
	}
	if hasLink {
		return nil, false
	}
	l.linkEmitted = true
	return append([]string{href}, inner...), true
}
