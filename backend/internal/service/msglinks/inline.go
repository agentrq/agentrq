// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package msglinks

import (
	"sort"
	"strings"
	"unicode/utf8"
)

// The inline lexer: marked's `inlineTokens` with the GFM inline rules, in its
// order. Emphasis and strikethrough are read only for where they end, which
// decides where a bare URL ends.

const (
	noPrev        rune = -1 // marked's prevChar is ''
	surrogatePrev rune = -2 // the low half of an astral character: no class matches it
)

func (l *lexer) inlineTokens(src string) []string {
	masked := ""
	maskedOnce := func() string {
		if masked == "" {
			masked = l.mask(src)
		}
		return masked
	}
	email := emailRuns(src)
	var ticks tickRuns
	var links []string
	prev, keepPrev := noPrev, false
	for pos := 0; pos < len(src); {
		if !keepPrev {
			prev = noPrev
		}
		keepPrev = false
		rest := src[pos:]
		if n := matchEscape(rest); n > 0 {
			pos += n
			continue
		}
		if n := l.tag(rest); n > 0 {
			pos += n
			continue
		}
		if n, found, ok := l.link(rest); ok {
			links = append(links, found...)
			pos += n
			continue
		}
		if n, found, ok := l.reflink(rest); ok {
			links = append(links, found...)
			pos += n
			continue
		}
		if n, found, ok := l.emStrong(src, pos, maskedOnce, prev); ok {
			links = append(links, found...)
			pos += n
			continue
		}
		if n := ticks.codespan(src, pos); n > 0 {
			pos += n
			continue
		}
		if n := matchBr(rest); n > 0 {
			pos += n
			continue
		}
		if n, found, ok := l.del(src, pos, maskedOnce, prev); ok {
			links = append(links, found...)
			pos += n
			continue
		}
		if n, href := matchAutolink(rest); n > 0 {
			links = append(links, href)
			pos += n
			continue
		}
		if !l.inLink && l.work <= l.budget {
			n, href, scanned := matchURL(rest, &l.steps)
			l.work += scanned
			if n > 0 {
				links = append(links, href)
				pos += n
				continue
			}
		}
		n := matchInlineText(src, pos, email)
		if last := lastUnit(src[pos : pos+n]); last != '_' {
			prev = last
		}
		keepPrev = true
		pos += n
	}
	return links
}

// lastUnit is `s.slice(-1)`: the last UTF-16 code unit.
func lastUnit(s string) rune {
	r, _ := lastRune(s)
	if r > 0xffff {
		return surrogatePrev
	}
	return r
}

func lastRune(s string) (rune, int) { return utf8.DecodeLastRuneInString(s) }

// matchEscape is a backslash escape of ASCII punctuation.
func matchEscape(s string) int {
	if len(s) > 1 && s[0] == '\\' && strings.IndexByte("!\"#$%&'()*+,-./:;<=>?@[]\\^_`{|}~", s[1]) >= 0 {
		return 2
	}
	return 0
}

// tag is inline HTML. An `<a ` starts a link, and marked reads no bare URL
// until `</a>`.
func (l *lexer) tag(s string) int {
	n := matchInlineHTML(s)
	if n == 0 {
		return 0
	}
	raw := strings.ToLower(s[:n])
	if !l.inLink && strings.HasPrefix(raw, "<a ") {
		l.inLink = true
	} else if l.inLink && strings.HasPrefix(raw, "</a>") {
		l.inLink = false
	}
	return n
}

func matchInlineHTML(s string) int {
	if len(s) < 2 || s[0] != '<' {
		return 0
	}
	switch {
	case strings.HasPrefix(s, "<!--"):
		switch {
		case strings.HasPrefix(s[4:], ">"):
			return 5
		case strings.HasPrefix(s[4:], "->"):
			return 6
		}
		if c := strings.Index(s[4:], "-->"); c >= 0 {
			return 4 + c + 3
		}
		return 0
	case s[1] == '/':
		j := 2
		if j == len(s) || !isASCIIAlpha(s[j]) {
			return 0
		}
		for j < len(s) && (isASCIIAlnum(s[j]) || s[j] == '-') {
			j++
		}
		j = skipSpace(s, j)
		if j < len(s) && s[j] == '>' {
			return j + 1
		}
		return 0
	case isASCIIAlpha(s[1]):
		j := 2
		for j < len(s) && (isASCIIAlnum(s[j]) || s[j] == '-') {
			j++
		}
		return max(tagRest(s, j, true), 0)
	case s[1] == '?':
		if c := strings.Index(s[2:], "?>"); c >= 0 {
			return 2 + c + 2
		}
	case strings.HasPrefix(s, "<![CDATA["):
		if c := strings.Index(s[9:], "]]>"); c >= 0 {
			return 9 + c + 3
		}
	case s[1] == '!':
		j := 2
		for j < len(s) && isASCIIAlpha(s[j]) {
			j++
		}
		if j > 2 && spaceAt(s, j) > 0 {
			if c := strings.IndexByte(s[j:], '>'); c >= 0 {
				return j + c + 1
			}
		}
	}
	return 0
}

// tickRuns indexes a source's runs of backticks by length, built when a code
// span is first looked for: an opening run whose closing run never comes would
// otherwise be searched for to the end, once per opening run.
type tickRuns struct {
	built bool
	at    map[int][]int // a run's length to where each run that long starts
}

// codespan is a code span at pos: a run of backticks to the next run as long.
func (t *tickRuns) codespan(src string, pos int) int {
	if src[pos] != '`' {
		return 0
	}
	if !t.built {
		t.built, t.at = true, map[int][]int{}
		for i := 0; i < len(src); {
			if src[i] != '`' {
				i++
				continue
			}
			n := countByte(src, i, '`')
			t.at[n] = append(t.at[n], i)
			i += n
		}
	}
	// The run is counted from pos, which an escaped backtick may put inside a
	// longer one; the closing run starts after it.
	run := countByte(src, pos, '`')
	starts := t.at[run]
	k := sort.SearchInts(starts, pos+run)
	if k == len(starts) {
		return 0
	}
	return starts[k] + run - pos
}

// matchBr is `^( {2,}|\\)\n(?!\s*$)`.
func matchBr(s string) int {
	i := countByte(s, 0, ' ')
	switch {
	case i >= 2:
	case strings.HasPrefix(s, "\\"):
		i = 1
	default:
		return 0
	}
	if i == len(s) || s[i] != '\n' || skipSpace(s, i+1) == len(s) {
		return 0
	}
	return i + 1
}

// matchAutolink is `<scheme:…>` or `<address@host>`: its length and href.
func matchAutolink(s string) (int, string) {
	if len(s) < 3 || s[0] != '<' {
		return 0, ""
	}
	if isASCIIAlpha(s[1]) {
		j := 2
		for j < len(s) && (isASCIIAlnum(s[j]) || s[j] == '+' || s[j] == '.' || s[j] == '-') {
			j++
		}
		if j-2 >= 1 && j-2 <= 31 && j < len(s) && s[j] == ':' {
			for k := j + 1; k < len(s); {
				r, n := runeAt(s, k)
				if r == '>' {
					return k + 1, s[1:k]
				}
				if isSpace(r) || r < 0x20 || r == '<' {
					break
				}
				k += n
			}
		}
	}
	at := 1
	for at < len(s) && (isASCIIAlnum(s[at]) || strings.IndexByte(".!#$%&'*+/=?^_`{|}~-", s[at]) >= 0) {
		at++
	}
	if at == 1 || at == len(s) || s[at] != '@' {
		return 0, ""
	}
	gt := at + 1
	for gt < len(s) && (isASCIIAlnum(s[gt]) || s[gt] == '-' || s[gt] == '.') {
		gt++
	}
	if gt == len(s) || s[gt] != '>' || !validDomain(s[at+1:gt]) {
		return 0, ""
	}
	return gt + 1, "mailto:" + s[1:gt]
}

// validDomain is two or more labels of letters, digits and inner hyphens, each
// at most 63 long.
func validDomain(d string) bool {
	labels := strings.Split(d, ".")
	if len(labels) < 2 {
		return false
	}
	for _, label := range labels {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
	}
	return true
}

// emailRuns marks each index where a run of the characters GFM allows before
// an address's `@` starts and reaches one.
func emailRuns(s string) []bool {
	at := make([]bool, len(s)+1)
	for i := len(s) - 1; i >= 0; i-- {
		at[i] = isTextEmailChar(s[i]) && (i+1 < len(s) && (s[i+1] == '@' || at[i+1]))
	}
	return at
}

func isTextEmailChar(c byte) bool {
	return isASCIIAlnum(c) || strings.IndexByte(".!#$%&'*+/=?_`{|}~-", c) >= 0
}

// protocolAt is `(?:https?|ftp):\/\/` at i, in any case.
func protocolAt(s string, i int) bool {
	for _, p := range []string{"http://", "https://", "ftp://"} {
		if _, ok := cutPrefixFold(s[i:], p); ok {
			return true
		}
	}
	return false
}

// spacesNewlineAt is ` {2,}\n` at i.
func spacesNewlineAt(s string, i int) bool {
	n := countByte(s, i, ' ')
	return n >= 2 && i+n < len(s) && s[i+n] == '\n'
}

// matchInlineText is GFM's inline text at pos: it runs to where another rule
// may start, such as a bare URL.
func matchInlineText(src string, pos int, email []bool) int {
	s := src[pos:]
	k := 1
	switch s[0] {
	case '`', '~':
		k = countByte(s, 0, s[0])
	default:
		_, k = runeAt(s, 0)
	}
	if k < len(s) && (s[k] == '`' || s[k] == '~') || spacesNewlineAt(s, k) || email[pos+k] {
		return k
	}
	for i := k; i < len(s); {
		c := s[i]
		if strings.IndexByte("\\<![`*~_", c) >= 0 || protocolAt(s, i) || strings.HasPrefix(s[i:], "www.") {
			return i
		}
		_, n := runeAt(s, i)
		if c != ' ' && spacesNewlineAt(s, i+n) || !isTextEmailChar(c) && email[pos+i+n] {
			return i + n
		}
		i += n
	}
	return len(s)
}

// matchURL is GFM's bare URL, or a bare address: its length and href, after
// the trailing punctuation is given back and markedAutolinks.js has cut it at
// a backtick, and how far it looked. A URL cut short is read again from where
// it stops, so that reach is work.
func matchURL(s string, steps *[]backpedalStep) (int, string, int) {
	prefix := ""
	for _, p := range []string{"https://", "http://", "ftp://"} {
		if _, ok := cutPrefixFold(s, p); ok {
			prefix = s[:len(p)]
			break
		}
	}
	if prefix == "" && strings.HasPrefix(s, "www.") {
		prefix = "www."
	}
	if prefix == "" {
		return matchBareEmail(s)
	}
	if len(s) == len(prefix) || !(isASCIIAlnum(s[len(prefix)]) || s[len(prefix)] == '-') {
		return matchBareEmail(s)
	}
	end := len(prefix)
	for end < len(s) {
		r, n := runeAt(s, end)
		if isSpace(r) || r == '<' {
			break
		}
		end += n
	}
	raw := backpedal(s[:end], steps)
	if cut := strings.IndexByte(raw, '`'); cut >= 0 {
		raw = strings.TrimRight(raw[:cut], "?!.,:*_~")
	}
	if prefix == "www." {
		return len(raw), "http://" + raw, end
	}
	return len(raw), raw, end
}

// matchBareEmail is GFM's bare address:
// `[A-Za-z0-9._+-]+(@)[a-zA-Z0-9-_]+(?:\.[a-zA-Z0-9-_]*[a-zA-Z0-9])+(?![\w-])`,
// and how far it looked.
func matchBareEmail(s string) (int, string, int) {
	at := 0
	for at < len(s) && (isASCIIAlnum(s[at]) || strings.IndexByte("._+-", s[at]) >= 0) {
		at++
	}
	if at == 0 || at == len(s) || s[at] != '@' {
		return 0, "", at
	}
	domainChar := func(c byte) bool { return isASCIIAlnum(c) || c == '-' || c == '_' }
	j := at + 1
	for j < len(s) && domainChar(s[j]) {
		j++
	}
	if j == at+1 {
		return 0, "", j
	}
	// Each dotted part must end in a letter or digit; the address ends after
	// the last such part of an unbroken chain.
	end, reach := -1, j
	for k := j; k < len(s) && s[k] == '.'; {
		r := k + 1
		for r < len(s) && domainChar(s[r]) {
			r++
		}
		reach = r
		if r == k+1 || !isASCIIAlnum(s[r-1]) {
			break
		}
		end, k = r, r
	}
	if end < 0 {
		return 0, "", reach
	}
	return end, "mailto:" + s[:end], reach
}

// backpedalStep is one part of a bare URL that backpedal has read.
type backpedalStep struct {
	start, end int
	run        bool // a run of trailing punctuation
}

func isBackpedalStop(c byte) bool { return strings.IndexByte("?!.,:;*_'\"~)", c) >= 0 }

// backpedal is marked's loop on a bare URL:
// `/(?:[^?!.,:;*_'"~()&]+|\([^)]*\)|&(?![a-zA-Z0-9]+;$)|[?!.,:;*_'"~)]+(?!$))+/`
// applied until the URL stops changing. Run naively each pass is linear and
// may take one character, so this scans once and, when the URL is cut, goes
// back only as far as the cut can change. buf is reused from URL to URL.
func backpedal(s string, buf *[]backpedalStep) string {
	type step = backpedalStep
	steps := (*buf)[:0]
	defer func() { *buf = steps }()
	n, i := len(s), 0
	cut := func(c int) {
		n, i = c, c
		for len(steps) > 0 && steps[len(steps)-1].start >= c {
			steps = steps[:len(steps)-1]
		}
		if k := len(steps) - 1; k >= 0 && steps[k].run && steps[k].end == c {
			i = steps[k].start
			steps = steps[:k]
		}
	}
	for i < n {
		c := s[i]
		switch {
		case c == '(':
			k := strings.IndexByte(s[i+1:n], ')')
			if k < 0 {
				cut(i)
				continue
			}
			steps = append(steps, step{start: i, end: i + k + 2})
		case c == '&':
			if entityToEnd(s[i+1 : n]) {
				cut(i)
				continue
			}
			steps = append(steps, step{start: i, end: i + 1})
		case isBackpedalStop(c):
			j := i + 1
			for j < n && isBackpedalStop(s[j]) {
				j++
			}
			if j == n {
				// Each pass gives back one character of a run that ends the
				// URL, until an entity before it (`&amp;`) ends it instead.
				q := i - 1
				for q >= 0 && isASCIIAlnum(s[q]) {
					q--
				}
				if s[i] == ';' && q >= 0 && q < i-1 && s[q] == '&' {
					cut(q)
				} else {
					cut(i)
				}
				continue
			}
			steps = append(steps, step{start: i, end: j, run: true})
		default:
			j := i + 1
			for j < n && s[j] != '(' && s[j] != '&' && !isBackpedalStop(s[j]) {
				j++
			}
			steps = append(steps, step{start: i, end: j})
		}
		i = steps[len(steps)-1].end
	}
	return s[:n]
}

// entityToEnd is `[a-zA-Z0-9]+;$`.
func entityToEnd(s string) bool {
	if len(s) < 2 || s[len(s)-1] != ';' {
		return false
	}
	for i := 0; i < len(s)-1; i++ {
		if !isASCIIAlnum(s[i]) {
			return false
		}
	}
	return true
}
