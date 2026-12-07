// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package msglinks

import "strings"

// Emphasis, strong and strikethrough, read for where they end: marked's
// `emStrong` and `del` tokenizers, which look for the closing delimiter in a
// copy of the text with links, code, HTML and escapes masked out.

// mask is that copy: the same length as src, byte for byte.
func (l *lexer) mask(src string) string {
	s := src
	if strings.Contains(s, "[") {
		s = l.maskReflinks(s)
	}
	return maskBlockSkip(maskEscapes(s))
}

// maskReflinks masks each reference link whose reference is defined, as
// written (marked checks the unfolded label here).
func (l *lexer) maskReflinks(s string) string {
	out := []byte(s)
	for i := 0; i < len(s); {
		if s[i] != '[' && s[i] != '!' {
			i++
			continue
		}
		n, ok := reflinkSearchAt(s[i:])
		if !ok {
			i++
			continue
		}
		m := s[i : i+n]
		start := strings.LastIndexByte(m, '[')
		if _, defined := l.defs[m[start+1:len(m)-1]]; defined {
			maskSpan(out, i, n)
		}
		i += n
	}
	return string(out)
}

// reflinkSearchAt is marked's `reflinkSearch`: a reference link, or a
// shortcut one that no `(` follows.
func reflinkSearchAt(s string) (int, bool) {
	i := 0
	if strings.HasPrefix(s, "![") {
		i = 1
	}
	if i >= len(s) || s[i] != '[' {
		return 0, false
	}
	if _, end, ok := matchLabel(s, i+1, func(k int) (int, bool) { return refEnd(s, k) }); ok {
		return end, true
	}
	r, ok := blockLabelEnd(s, i+1)
	if !ok {
		return 0, false
	}
	end := r + 1
	if strings.HasPrefix(s[end:], "[]") && !strings.HasPrefix(s[end+2:], "(") {
		return end + 2, true
	}
	if strings.HasPrefix(s[end:], "(") {
		return 0, false
	}
	return end, true
}

// maskSpan writes `[aaa…]` over n bytes at i.
func maskSpan(out []byte, i, n int) {
	out[i] = '['
	for k := i + 1; k < i+n-1; k++ {
		out[k] = 'a'
	}
	out[i+n-1] = ']'
}

// maskEscapes writes `+` over each backslash escape of punctuation.
func maskEscapes(s string) string {
	if !strings.Contains(s, "\\") {
		return s
	}
	out := []byte(s)
	for i := 0; i < len(s); {
		if s[i] == '\\' {
			if r, n := runeAt(s, i+1); n > 0 && isPunct(r) {
				for k := i; k < i+1+n; k++ {
					out[k] = '+'
				}
				i += 1 + n
				continue
			}
		}
		i++
	}
	return string(out)
}

// maskBlockSkip masks marked's `blockSkip`: inline links, code spans and
// HTML tags.
func maskBlockSkip(s string) string {
	out := []byte(s)
	for i := 0; i < len(s); {
		n := 0
		switch s[i] {
		case '[':
			n = skipInlineLink(s, i)
		case '`':
			if i == 0 || s[i-1] != '`' {
				n = codeUnit(s, i)
			}
		case '<':
			if i+1 < len(s) && s[i+1] != ' ' {
				if c := strings.IndexAny(s[i+1:], "<>"); c >= 0 && s[i+1+c] == '>' {
					n = c + 2
				}
			}
		}
		if n > 0 {
			maskSpan(out, i, n)
			i += n
			continue
		}
		i++
	}
	return string(out)
}

// codeUnit is `(`+)[^`]+\1(?!`)` at i: its length, or 0.
func codeUnit(s string, i int) int {
	run := countByte(s, i, '`')
	c := strings.IndexByte(s[i+run:], '`')
	if c <= 0 {
		return 0
	}
	q := i + run + c
	if countByte(s, q, '`') != run {
		return 0
	}
	return q + run - i
}

// skipInlineLink is blockSkip's link:
// `\[(?:[^\[\]`]|code)*?\]\((?:\\[\s\S]|[^\\\(\)]|\((?:\\[\s\S]|[^\\\(\)])*\))*\)`.
func skipInlineLink(s string, i int) int {
	j := i + 1
	for {
		if j >= len(s) || s[j] == '[' {
			return 0
		}
		if s[j] == ']' {
			break
		}
		if s[j] == '`' {
			n := codeUnit(s, j)
			if n == 0 {
				return 0
			}
			j += n
			continue
		}
		j++
	}
	if j+1 >= len(s) || s[j+1] != '(' {
		return 0
	}
	p := j + 2
	for p < len(s) {
		switch s[p] {
		case '\\':
			if p+1 == len(s) {
				return 0
			}
			p += 2
			continue
		case ')':
			return p + 1 - i
		case '(':
			k := p + 1
			for k < len(s) && s[k] != ')' && s[k] != '(' {
				if s[k] == '\\' {
					k++
				}
				k++
			}
			if k >= len(s) || s[k] != ')' {
				return 0
			}
			p = k + 1
			continue
		}
		p++
	}
	return 0
}

// classes is the character classes a delimiter rule uses: GFM's, where `~`
// is not punctuation, or CommonMark's.
type classes struct{ gfm bool }

func (c classes) punct(r rune) bool { return r >= 0 && isPunct(r) && !(c.gfm && r == '~') }

func (c classes) punctSpace(r rune) bool { return r >= 0 && (isSpace(r) || c.punct(r)) }

func (c classes) notPunctSpace(r rune) bool {
	return r >= 0 && (!isSpace(r) && !isPunct(r) || c.gfm && r == '~')
}

// delimiter is one match of a closing-delimiter rule: where it starts (at the
// character before the run), where it ends, the alternative that matched (0
// for one with no run) and the run's length.
type delimiter struct{ start, end, group, run int }

// nextDelimiter finds the next match of marked's `emStrongRDelimAst`,
// `emStrongRDelimUnd` or `delRDelim` in m from i, or group -1.
func (l *lexer) nextDelimiter(m string, i int, d byte) delimiter {
	c := classes{gfm: d == '*'}
	for i < len(m) {
		if i == 0 && d != '~' {
			if end := orphanSkip(m, d); end > 0 {
				return delimiter{0, end, 0, 0}
			}
		}
		r, rn := runeAt(m, i)
		if m[i] != d && (d != '~' || i == 0) {
			// `[^d]+(?=[^d])`: up to the last character before the run.
			j := i
			for j < len(m) && m[j] != d {
				j++
			}
			if _, n := lastRune(m[i:j]); j-n > i {
				return delimiter{i, j - n, 0, 0}
			}
		}
		if m[i] != d {
			run := countByte(m, i+rn, d)
			if run > 0 {
				after := i + rn + run
				next, _ := runeAt(m, after)
				if after == len(m) {
					next = noPrev
				}
				if g := delimiterGroup(c, d, r, next); g > 0 && (d != '~' || run <= 2) {
					return delimiter{i, after, g, run}
				}
			}
		}
		i += rn
		l.work++
	}
	return delimiter{group: -1}
}

// orphanSkip is the rules' first alternative, `^[^_*]*?__[^_*]*?\*[^_*]*?(?=__)`
// (or the same with `**` and `_`): its length, or 0.
func orphanSkip(m string, d byte) int {
	pair, single := "__", byte('*')
	if d == '_' {
		pair, single = "**", '_'
	}
	a := strings.IndexAny(m, "_*")
	if a < 0 || !strings.HasPrefix(m[a:], pair) {
		return 0
	}
	b := strings.IndexAny(m[a+2:], "_*")
	if b < 0 || m[a+2+b] != single {
		return 0
	}
	c := strings.IndexAny(m[a+3+b:], "_*")
	if c < 0 || !strings.HasPrefix(m[a+3+b+c:], pair) {
		return 0
	}
	return a + 3 + b + c
}

// delimiterGroup is which of the six delimiter alternatives a run after r,
// and before next (noPrev at the end), matches, or 0. The run is maximal, so
// neither is the delimiter itself.
func delimiterGroup(c classes, d byte, r, next rune) int {
	end := next == noPrev
	switch {
	case c.punct(r) && (end || isSpace(next)):
		return 1
	case c.notPunctSpace(r) && (end || c.punctSpace(next)):
		return 2
	case c.punctSpace(r) && c.notPunctSpace(next):
		return 3
	case isSpace(r) && c.punct(next):
		return 4
	case c.punct(r) && c.punct(next):
		return 5
	case d != '_' && c.notPunctSpace(r) && c.notPunctSpace(next):
		return 6
	}
	return 0
}

// emStrong is emphasis or strong emphasis at pos, read for its length and
// the links inside it.
func (l *lexer) emStrong(src string, pos int, masked func() string, prev rune) (int, []string, bool) {
	d := src[pos]
	if d != '*' && d != '_' || l.work > l.budget {
		return 0, nil, false
	}
	run := countByte(src, pos, d)
	r, rn := runeAt(src, pos+run)
	if rn == 0 {
		return 0, nil, false
	}
	gfm := classes{gfm: true}
	punctNext := gfm.punct(r)
	if !punctNext && isSpace(r) {
		return 0, nil, false
	}
	if d == '_' && !punctNext && prev >= 0 && isAlnum(prev) {
		return 0, nil, false
	}
	if punctNext && prev != noPrev && !prevIsPunctuation(prev) {
		return 0, nil, false
	}
	m := masked()[pos+run:]
	total, mid := run, 0
	for i := 0; ; {
		dl := l.nextDelimiter(m, i, d)
		if dl.group < 0 {
			return 0, nil, false
		}
		l.work += dl.end - i
		i = dl.end
		if dl.group == 0 {
			continue
		}
		if dl.group == 3 || dl.group == 4 {
			total += dl.run
			continue
		}
		if dl.group == 5 || dl.group == 6 {
			if run%3 != 0 && (run+dl.run)%3 == 0 {
				mid += dl.run
				continue
			}
			if prev == rune(d) {
				return 0, nil, false
			}
		}
		total -= dl.run
		if total > 0 {
			continue
		}
		rLength := min(dl.run, dl.run+total+mid)
		_, lastLen := runeAt(m, dl.start)
		raw := src[pos : pos+run+dl.start+lastLen+rLength]
		cut := 2
		if min(run, rLength)%2 == 1 {
			cut = 1
		}
		l.work += len(raw)
		return len(raw), l.inlineTokens(raw[cut : len(raw)-cut]), true
	}
}

// prevIsPunctuation is `^((?![*_])[\s\p{P}\p{S}])`.
func prevIsPunctuation(r rune) bool {
	return r >= 0 && r != '*' && r != '_' && (isSpace(r) || isPunct(r))
}

// del is GFM strikethrough at pos, with one or two tildes.
func (l *lexer) del(src string, pos int, masked func() string, prev rune) (int, []string, bool) {
	if src[pos] != '~' || l.work > l.budget {
		return 0, nil, false
	}
	run := countByte(src, pos, '~')
	r, rn := runeAt(src, pos+run)
	if run > 2 || rn == 0 || isSpace(r) {
		return 0, nil, false
	}
	common := classes{}
	if common.punct(r) && prev != noPrev && !prevIsPunctuation(prev) {
		return 0, nil, false
	}
	m := masked()[pos+run:]
	total := run
	for i := 0; ; {
		dl := l.nextDelimiter(m, i, '~')
		if dl.group < 0 {
			return 0, nil, false
		}
		l.work += dl.end - i
		i = dl.end
		if dl.group == 0 || dl.run != run {
			continue
		}
		if dl.group == 3 || dl.group == 4 {
			total += dl.run
			continue
		}
		total -= dl.run
		if total > 0 {
			continue
		}
		rLength := min(dl.run, dl.run+total)
		_, lastLen := runeAt(m, dl.start)
		raw := src[pos : pos+run+dl.start+lastLen+rLength]
		l.work += len(raw)
		return len(raw), l.inlineTokens(raw[run : len(raw)-run]), true
	}
}
