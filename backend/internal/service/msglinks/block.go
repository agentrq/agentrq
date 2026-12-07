// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package msglinks

import "strings"

// The block lexer: marked's `blockTokens` and the GFM block rules it tries, in
// its order. Only what decides which text is read for links is kept: code and
// raw HTML are skipped, everything else hands its text to the inline lexer.

type blockKind uint8

const (
	blockSpace blockKind = iota + 1
	blockCode
	blockHeading
	blockHr
	blockQuote
	blockList
	blockListItem
	blockHTML
	blockDef
	blockTable
	blockParagraph
	blockText
)

type block struct {
	kind     blockKind
	raw      string
	text     string
	item     *inlineItem   // the inline text of a paragraph, text or heading
	cells    []*inlineItem // a table's header cells, then its rows' cells
	children []*block
	// newlines is how many blank lines marked adds to raw after the block;
	// counted, as a definition repeated many times adds one each.
	newlines int
}

// fullRaw is raw with the blank lines marked gives it after the block.
func (b *block) fullRaw() string {
	return b.raw + strings.Repeat("\n", b.newlines)
}

// inlineItem is one entry of marked's inline queue: text the inline lexer
// reads once every block is known, and the links it found there. A paragraph
// that grows line by line keeps its lines apart until it is read.
type inlineItem struct {
	src   string
	more  []string
	links []string
}

func (it *inlineItem) add(s string) { it.more = append(it.more, s) }

func (it *inlineItem) text() string {
	if len(it.more) > 0 {
		it.src += strings.Join(it.more, "")
		it.more = nil
	}
	return it.src
}

type lexer struct {
	defs        map[string]string // a reference's label, lowercased, to its href
	queue       []*inlineItem
	top         bool
	inLink      bool
	linkEmitted bool
	// work counts the steps spent looking for where emphasis, a link or a
	// bare URL ends, which marked repeats from every place one may start;
	// past budget, no more is looked for, so a message costs time in line
	// with its length.
	work, budget int
	// nested counts the bytes that quotes and lists hand to the block lexer
	// again, once per level; past nestBudget, no deeper quote or list is
	// read, so neither time nor memory grows with the square of the depth.
	nested, nestBudget int
	// steps is backpedal's buffer, kept so a URL read again costs no memory.
	steps []backpedalStep
}

func (l *lexer) inline(src string) *inlineItem {
	item := &inlineItem{src: src}
	l.queue = append(l.queue, item)
	return item
}

func (l *lexer) popQueued() {
	if n := len(l.queue); n > 0 {
		l.queue = l.queue[:n-1]
	}
}

func (l *lexer) blockTokens(src string, tokens []*block, lastParagraphClipped bool) []*block {
	// A setext heading searched for from a line and not found is not found
	// from any later line the search passed either: remember where it stopped,
	// as the length of src left there.
	noLheading := -1
	for src != "" {
		var last *block
		if len(tokens) > 0 {
			last = tokens[len(tokens)-1]
		}
		if n := matchSpace(src); n > 0 {
			if n == 1 && last != nil {
				last.newlines++
			} else {
				tokens = append(tokens, &block{kind: blockSpace, raw: src[:n]})
			}
			src = src[n:]
			continue
		}
		if n := matchCode(src); n > 0 {
			raw := trimTrailingBlankLines(src[:n])
			src = src[len(raw):]
			if last != nil && (last.kind == blockParagraph || last.kind == blockText) {
				last.item.add("\n" + removeCodeIndent(raw))
			} else {
				tokens = append(tokens, &block{kind: blockCode, raw: raw})
			}
			continue
		}
		if n := matchFences(src); n > 0 {
			tokens = append(tokens, &block{kind: blockCode, raw: src[:n]})
			src = src[n:]
			continue
		}
		if n, text, ok := matchHeading(src); ok {
			tokens = append(tokens, &block{kind: blockHeading, raw: src[:n], item: l.inline(text)})
			src = src[n:]
			continue
		}
		if n := matchHr(src, 3, true); n >= 0 {
			tokens = append(tokens, &block{kind: blockHr, raw: src[:n]})
			src = src[n:]
			continue
		}
		if t := l.blockquote(src); t != nil {
			tokens = append(tokens, t)
			src = from(src, len(t.raw))
			continue
		}
		if t := l.list(src); t != nil {
			tokens = append(tokens, t)
			src = from(src, len(t.raw))
			continue
		}
		if n := matchHTMLBlock(src); n > 0 {
			raw := trimTrailingBlankLines(src[:n])
			tokens = append(tokens, &block{kind: blockHTML, raw: raw})
			src = src[len(raw):]
			continue
		}
		if n, tag, href, ok := matchDef(src); ok {
			raw := src[:n]
			src = src[n:]
			if last != nil && (last.kind == blockParagraph || last.kind == blockText) {
				last.item.add("\n" + raw)
			} else if _, ok := l.defs[tag]; !ok {
				l.defs[tag] = href
				tokens = append(tokens, &block{kind: blockDef, raw: raw})
			}
			continue
		}
		if t := l.table(src); t != nil {
			tokens = append(tokens, t)
			src = from(src, len(t.raw))
			continue
		}
		if len(src) < noLheading || noLheading < 0 {
			n, text, stop := matchLheading(src)
			if n > 0 {
				tokens = append(tokens, &block{kind: blockHeading, raw: src[:n], item: l.inline(text)})
				src = src[n:]
				continue
			}
			if stop >= 0 {
				noLheading = len(src) - stop
			}
		}
		if l.top {
			// The space rule took every newline, so a paragraph starts here.
			n := paragraphEnd(src, 0, true)
			text := src[:n]
			item := l.inline(text)
			if lastParagraphClipped && last != nil && last.kind == blockParagraph {
				l.popQueued()
				last.item.add("\n" + text)
			} else {
				tokens = append(tokens, &block{kind: blockParagraph, item: item})
			}
			lastParagraphClipped = false
			src = src[n:]
			continue
		}
		n := lineEnd(src, 0)
		text := src[:n]
		item := l.inline(text)
		src = src[n:]
		if last != nil && last.kind == blockText {
			l.popQueued()
			last.item.add("\n" + text)
		} else {
			tokens = append(tokens, &block{kind: blockText, item: item})
		}
	}
	l.top = true
	return tokens
}

// matchSpace is `^(?:[ \t]*(?:\n|$))+`.
func matchSpace(s string) int {
	end, i := 0, 0
	for {
		j := skipBytes(s, i, " \t")
		if j == len(s) {
			return j
		}
		if s[j] != '\n' {
			return end
		}
		i = j + 1
		end = i
	}
}

// codeIndent is `(?: {4}| {0,3}\t)` at i: where the code starts, or -1.
func codeIndent(s string, i int) int {
	if strings.HasPrefix(s[i:], "    ") {
		return i + 4
	}
	j := spacesUpTo(s, i, 3)
	if j < len(s) && s[j] == '\t' {
		return j + 1
	}
	return -1
}

// matchCode is an indented code block:
// `^((?: {4}| {0,3}\t)[^\n]+(?:\n(?:[ \t]*(?:\n|$))*)?)+`.
func matchCode(s string) int {
	i, end := 0, 0
	for i < len(s) {
		j := codeIndent(s, i)
		if j < 0 || j == len(s) || s[j] == '\n' {
			break
		}
		i = lineEnd(s, j)
		end = i
		if i == len(s) {
			break
		}
		i++
		end = i
		for {
			k := skipBytes(s, i, " \t")
			if k == len(s) {
				i, end = k, k
				break
			}
			if s[k] != '\n' {
				break
			}
			i = k + 1
			end = i
		}
	}
	return end
}

// isBlankLine is `^[ \t]*$`.
func isBlankLine(line string) bool { return skipBytes(line, 0, " \t") == len(line) }

func trimTrailingBlankLines(s string) string {
	lines := strings.Split(s, "\n")
	end := len(lines) - 1
	for end >= 0 && isBlankLine(lines[end]) {
		end--
	}
	if len(lines)-end <= 2 {
		return s
	}
	return strings.Join(lines[:end+1], "\n")
}

// removeCodeIndent is `.replace(/^(?: {1,4}| {0,3}\t)/gm, ”)`.
func removeCodeIndent(s string) string {
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		if n := countByte(line, 0, ' '); n > 0 {
			lines[i] = line[min(n, 4):]
		} else if strings.HasPrefix(line, "\t") {
			lines[i] = line[1:]
		}
	}
	return strings.Join(lines, "\n")
}

// matchFences is a fenced code block, to its closing fence or the end.
func matchFences(s string) int {
	i := spacesUpTo(s, 0, 3)
	if i == len(s) || (s[i] != '`' && s[i] != '~') {
		return 0
	}
	run := countByte(s, i, s[i])
	if run < 3 {
		return 0
	}
	fence := s[i : i+run]
	e := lineEnd(s, i+run)
	if s[i] == '`' && strings.IndexByte(s[i+run:e], '`') >= 0 {
		return 0
	}
	at := e
	if at < len(s) {
		at++
	}
	for {
		if end, ok := closingFence(s, at, fence); ok {
			return end
		}
		if at == len(s) {
			return at
		}
		at = lineEnd(s, at)
		if at == len(s) {
			return at
		}
		at++
	}
}

// closingFence is ` {0,3}\1[~`]* *(?=\n|$)` at i.
func closingFence(s string, i int, fence string) (int, bool) {
	j := spacesUpTo(s, i, 3)
	if !strings.HasPrefix(s[j:], fence) {
		return 0, false
	}
	j = skipBytes(s, j+len(fence), "~`")
	j = skipBytes(s, j, " ")
	return j, j == len(s) || s[j] == '\n'
}

// atxHeadingStart is ` {0,3}#{1,6}(?:\s|$)` at i.
func atxHeadingStart(s string, i int) bool {
	j := spacesUpTo(s, i, 3)
	h := countByte(s, j, '#')
	return h >= 1 && h <= 6 && (j+h == len(s) || spaceAt(s, j+h) > 0)
}

// matchHeading is `^ {0,3}(#{1,6})(?=\s|$)(.*)(?:\n+|$)`: how much it takes,
// leaving the newlines, and the heading's text.
func matchHeading(s string) (int, string, bool) {
	if !atxHeadingStart(s, 0) {
		return 0, "", false
	}
	j := spacesUpTo(s, 0, 3)
	j += countByte(s, j, '#')
	d := dotEnd(s, j)
	if d < len(s) && s[d] != '\n' {
		return 0, "", false
	}
	text := jsTrim(s[j:d])
	if strings.HasSuffix(text, "#") {
		trimmed := rtrim(text, '#')
		if trimmed == "" || strings.HasSuffix(trimmed, " ") || strings.HasSuffix(trimmed, "\t") {
			text = jsTrim(trimmed)
		}
	}
	return d, text, true
}

// matchHr is a thematic break: at most maxIndent spaces, then three or more
// of one of `-`, `_` or `*` with spaces (and tabs, when tabs is set) between,
// to the end of the line. It gives the line's length, or -1.
func matchHr(s string, maxIndent int, tabs bool) int {
	i := spacesUpTo(s, 0, maxIndent)
	if i == len(s) || (s[i] != '-' && s[i] != '_' && s[i] != '*') {
		return -1
	}
	c, count := s[i], 0
	for ; i < len(s) && s[i] != '\n'; i++ {
		switch {
		case s[i] == c:
			count++
		case s[i] == ' ' || (tabs && s[i] == '\t'):
		default:
			return -1
		}
	}
	if count < 3 {
		return -1
	}
	return i
}

// bulletAt is a list marker at i: `[*+-]`, or `\d{1,9}[.)]` when ordered
// allows it (otherwise only `1[.)]`). It gives the index after it, or -1.
func bulletAt(s string, i int, anyNumber bool) int {
	if i >= len(s) {
		return -1
	}
	if s[i] == '*' || s[i] == '+' || s[i] == '-' {
		return i + 1
	}
	n := 0
	for i+n < len(s) && isASCIIDigit(s[i+n]) {
		n++
	}
	if n == 0 || n > 9 || (!anyNumber && (n != 1 || s[i] != '1')) {
		return -1
	}
	if i+n < len(s) && (s[i+n] == '.' || s[i+n] == ')') {
		return i + n + 1
	}
	return -1
}

// blockTags are the HTML block tags of CommonMark's sixth kind.
var blockTags = map[string]bool{}

func init() {
	for _, t := range strings.Split("address|article|aside|base|basefont|blockquote|body|caption|center|col|colgroup|dd|details|dialog|dir|div|dl|dt|fieldset|figcaption|figure|footer|form|frame|frameset|h1|h2|h3|h4|h5|h6|head|header|hr|html|iframe|legend|li|link|main|menu|menuitem|meta|nav|noframes|ol|optgroup|option|p|param|search|section|summary|table|tbody|td|tfoot|th|thead|title|tr|track|ul", "|") {
		blockTags[t] = true
	}
}

// blockTagAt is `</?(tag)(?: +|\n|/?>)` at i: the index after it, or -1. With
// fold, the tag's name is matched in any case.
func blockTagAt(s string, i int, fold bool) int {
	if i >= len(s) || s[i] != '<' {
		return -1
	}
	j := i + 1
	if j < len(s) && s[j] == '/' {
		j++
	}
	k := j
	for k < len(s) && (isASCIIDigit(s[k]) || (fold && isASCIIAlpha(s[k])) || (s[k] >= 'a' && s[k] <= 'z')) {
		k++
	}
	if k == j || !blockTags[strings.ToLower(s[j:k])] || k == len(s) {
		return -1
	}
	switch {
	case s[k] == ' ':
		return skipBytes(s, k, " ")
	case s[k] == '\n' || s[k] == '>':
		return k + 1
	case strings.HasPrefix(s[k:], "/>"):
		return k + 2
	}
	return -1
}

// htmlInterrupts is the HTML a paragraph or a table row stops at:
// `</?(?:tag)(?: +|\n|/?>)|<(?:script|pre|style|textarea|!--)`, in lower case.
func htmlInterrupts(s string, i int) bool {
	if blockTagAt(s, i, false) >= 0 {
		return true
	}
	for _, p := range []string{"<script", "<pre", "<style", "<textarea", "<!--"} {
		if strings.HasPrefix(s[i:], p) {
			return true
		}
	}
	return false
}

// fenceStart is ` {0,3}(?:`{3,}(?=[^`\n]*(?:\n|$))|~~~)` at i.
func fenceStart(s string, i int) bool {
	j := spacesUpTo(s, i, 3)
	if strings.HasPrefix(s[j:], "~~~") {
		return true
	}
	run := countByte(s, j, '`')
	return run >= 3 && strings.IndexByte(s[j+run:lineEnd(s, j+run)], '`') < 0
}

// paragraphEnd is where a paragraph that starts at i ends: its lines run on
// until one that starts another block. top is the top-level GFM paragraph,
// which a table can interrupt; otherwise it is a blockquote's paragraph, which
// any list marker interrupts.
func paragraphEnd(s string, i int, top bool) int {
	e := lineEnd(s, i)
	for e < len(s) {
		at := e + 1
		if at == len(s) || s[at] == '\n' || paragraphInterrupted(s, at, top) {
			break
		}
		e = lineEnd(s, at)
	}
	return e
}

func paragraphInterrupted(s string, at int, top bool) bool {
	if matchHr(s[at:], 3, true) >= 0 || atxHeadingStart(s, at) || fenceStart(s, at) || htmlInterrupts(s, at) {
		return true
	}
	j := spacesUpTo(s, at, 3)
	if j < len(s) && s[j] == '>' {
		return true
	}
	if b := bulletAt(s, j, !top); b >= 0 {
		if top {
			k := skipBytes(s, b, " \t")
			if k > b && k < len(s) && s[k] != '\n' {
				return true
			}
		} else if b == len(s) || s[b] == ' ' || s[b] == '\t' || s[b] == '\n' {
			return true
		}
	}
	if k := skipBytes(s, at, " \t"); k > at && k < len(s) && s[k] == '\n' {
		return true
	}
	return top && tableStart(s, at)
}

// tableStart is GFM's table at i: a header line, then a delimiter row.
func tableStart(s string, i int) bool {
	_, _, _, ok := tableHead(s, i)
	return ok
}

// tableHead is `^ *([^\n ].*)\n {0,3}(delimiter)(?:\n|$)` at i: the header,
// the delimiter row and where the row ends.
func tableHead(s string, i int) (string, string, int, bool) {
	h := skipBytes(s, i, " ")
	if h == len(s) || s[h] == '\n' {
		return "", "", 0, false
	}
	_, n := runeAt(s, h)
	d := dotEnd(s, h+n)
	if d == len(s) || s[d] != '\n' {
		return "", "", 0, false
	}
	j := spacesUpTo(s, d+1, 3)
	k := matchDelimiterRow(s, j)
	if k < 0 || (k < len(s) && s[k] != '\n') {
		return "", "", 0, false
	}
	return s[h:d], s[j:k], k, true
}

// matchDelimiterRow is
// `(?:\| *)?:?-+:? *(?:\| *:?-+:? *)*(?:\| *)?` at i: where it ends, or -1.
func matchDelimiterRow(s string, i int) int {
	cell := func(i int) int {
		if i < len(s) && s[i] == ':' {
			i++
		}
		n := countByte(s, i, '-')
		if n == 0 {
			return -1
		}
		i += n
		if i < len(s) && s[i] == ':' {
			i++
		}
		return skipBytes(s, i, " ")
	}
	if i < len(s) && s[i] == '|' {
		i = skipBytes(s, i+1, " ")
	}
	if i = cell(i); i < 0 {
		return -1
	}
	for i < len(s) && s[i] == '|' {
		k := skipBytes(s, i+1, " ")
		c := cell(k)
		if c < 0 {
			return k
		}
		i = c
	}
	return i
}

// codeLineStart is `(?: {4}| {0,3}\t)[^\n]` at i.
func codeLineStart(s string, i int) bool {
	j := codeIndent(s, i)
	return j >= 0 && j < len(s) && s[j] != '\n'
}

// tableRowEnds is what ends a table's rows at i.
func tableRowEnds(s string, i int) bool {
	if k := skipBytes(s, i, " "); k < len(s) && s[k] == '\n' {
		return true
	}
	if matchHr(s[i:], 3, true) >= 0 || atxHeadingStart(s, i) || codeLineStart(s, i) || fenceStart(s, i) || htmlInterrupts(s, i) {
		return true
	}
	j := spacesUpTo(s, i, 3)
	if j < len(s) && s[j] == '>' {
		return true
	}
	b := bulletAt(s, j, false)
	return b >= 0 && b < len(s) && (s[b] == ' ' || s[b] == '\t')
}

func (l *lexer) table(s string) *block {
	header, delimiter, k, ok := tableHead(s, 0)
	if !ok || !strings.ContainsAny(delimiter, "|:") {
		return nil
	}
	end, rows := k, ""
	if k < len(s) {
		p := k + 1
		for p < len(s) && !tableRowEnds(s, p) {
			e := dotEnd(s, p)
			if e < len(s) && s[e] != '\n' {
				break
			}
			if e < len(s) {
				e++
			}
			p = e
		}
		rows = s[k+1 : p]
		end = skipBytes(s, p, "\n")
	}
	headers := splitCells(header, 0)
	aligns := strings.TrimPrefix(delimiter, "|")
	if t := strings.TrimRight(aligns, " "); strings.HasSuffix(t, "|") {
		aligns = t[:len(t)-1]
	}
	if len(headers) != len(strings.Split(aligns, "|")) {
		return nil
	}
	t := &block{kind: blockTable, raw: rtrim(s[:end], '\n')}
	for _, h := range headers {
		t.cells = append(t.cells, l.inline(h))
	}
	if jsTrim(rows) != "" {
		if i := strings.LastIndexByte(rows, '\n'); i >= 0 && isBlankLine(rows[i+1:]) {
			rows = rows[:i]
		}
		for _, row := range strings.Split(rows, "\n") {
			for _, cell := range splitCells(row, len(headers)) {
				t.cells = append(t.cells, l.inline(cell))
			}
		}
	}
	return t
}

// splitCells is marked's helper of that name.
func splitCells(row string, count int) []string {
	var b strings.Builder
	for i := 0; i < len(row); i++ {
		if row[i] == '|' {
			escaped := false
			for j := i - 1; j >= 0 && row[j] == '\\'; j-- {
				escaped = !escaped
			}
			if !escaped {
				b.WriteByte(' ')
			}
		}
		b.WriteByte(row[i])
	}
	cells := strings.Split(b.String(), " |")
	if jsTrim(cells[0]) == "" {
		cells = cells[1:]
	}
	if len(cells) > 0 && jsTrim(cells[len(cells)-1]) == "" {
		cells = cells[:len(cells)-1]
	}
	if count > 0 {
		for len(cells) < count {
			cells = append(cells, "")
		}
		cells = cells[:count]
	}
	for i := range cells {
		cells[i] = strings.ReplaceAll(jsTrim(cells[i]), `\|`, "|")
	}
	return cells
}

// lheadingBlocked is what a setext heading's first line (or, with next, a
// following line) may not start with.
func lheadingBlocked(s string, i int, next bool) bool {
	if next {
		for j := i; j < len(s); {
			if s[j] == '\n' {
				return true
			}
			n := spaceAt(s, j)
			if n == 0 {
				break
			}
			j += n
		}
	}
	j := spacesUpTo(s, i, 3)
	if b := bulletAt(s, j, true); b >= 0 && b < len(s) && s[b] == ' ' {
		return true
	}
	if codeIndent(s, i) >= 0 || atxHeadingStart(s, i) {
		return true
	}
	if j < len(s) && s[j] == '>' {
		return true
	}
	if countByte(s, j, '`') >= 3 || countByte(s, j, '~') >= 3 {
		return true
	}
	e := lineEnd(s, i)
	if e == len(s) {
		return false
	}
	// ` {0,3}<[^\n>]+>\n`
	if j < len(s) && s[j] == '<' {
		if gt := strings.IndexByte(s[j:e], '>'); gt > 1 && j+gt == e-1 {
			return true
		}
	}
	// ` {0,3}\|?(?:[:\- ]*\|)+[\:\- ]*\n`
	line := s[i:e]
	return strings.Contains(line, "|") && strings.Trim(line, " :-|") == ""
}

// matchLheading is a setext heading: the text up to a `===` or `---` line,
// its length and text. Without one, stop is where the search ended, or -1
// if it never left the first line's start.
func matchLheading(s string) (n int, text string, stop int) {
	if lheadingBlocked(s, 0, false) {
		return 0, "", -1
	}
	i := 0
	for i < len(s) {
		if i > 0 && s[i] == '\n' {
			if end, ok := setextUnderline(s, i+1); ok {
				return end, jsTrim(s[:i]), 0
			}
		}
		r, n := runeAt(s, i)
		if r == '\n' {
			if lheadingBlocked(s, i+1, true) {
				break
			}
		} else if isLineEnd(r) {
			break
		}
		i += n
	}
	return 0, "", i
}

// setextUnderline is ` {0,3}(=+|-+) *(?:\n+|$)` at i: the end of its line.
func setextUnderline(s string, i int) (int, bool) {
	j := spacesUpTo(s, i, 3)
	if j == len(s) || (s[j] != '=' && s[j] != '-') {
		return 0, false
	}
	j = skipBytes(s, j+countByte(s, j, s[j]), " ")
	return j, j == len(s) || s[j] == '\n'
}

// matchDef is a link reference definition: its length without the newlines
// after it, its label as references find it, and its href.
func matchDef(s string) (int, string, string, bool) {
	i := spacesUpTo(s, 0, 3)
	if i == len(s) || s[i] != '[' {
		return 0, "", "", false
	}
	j, ok := blockLabelEnd(s, i+1)
	if !ok || !strings.HasPrefix(s[j:], "]:") {
		return 0, "", "", false
	}
	label := s[i+1 : j]
	k := skipBytes(s, j+2, " ")
	if k < len(s) && s[k] == '\n' {
		k = skipBytes(s, k+1, " \t")
	}
	if k == len(s) || spaceAt(s, k) > 0 {
		return 0, "", "", false
	}
	var hrefEnds []int
	if s[k] == '<' {
		d := dotEnd(s, k)
		for g := k + 1; g < d; g++ {
			if s[g] == '>' {
				hrefEnds = append(hrefEnds, g+1)
			}
		}
	} else {
		e := k
		for e < len(s) && spaceAt(s, e) == 0 {
			_, n := runeAt(s, e)
			e += n
		}
		hrefEnds = []int{e}
	}
	for _, h := range hrefEnds {
		if end, ok := defRest(s, h); ok {
			href := s[k:h]
			if strings.HasPrefix(href, "<") {
				href = href[1 : len(href)-1]
			}
			return end, strings.ToLower(collapseSpace(label)), unescapePunct(href), true
		}
	}
	return 0, "", "", false
}

// blockLabelEnd is `(?!\s*\])(?:\\[\s\S]|[^\[\]\\])+` from i: the index of the
// `]` after it.
func blockLabelEnd(s string, i int) (int, bool) {
	j := i
	for j < len(s) && s[j] != ']' {
		switch s[j] {
		case '[':
			return 0, false
		case '\\':
			if j+1 == len(s) {
				return 0, false
			}
			_, n := runeAt(s, j+1)
			j += 1 + n
		default:
			_, n := runeAt(s, j)
			j += n
		}
	}
	if j == len(s) || skipSpace(s, i) >= j {
		return 0, false
	}
	return j, true
}

// defRest is what follows a definition's href at i: an optional title, then
// the end of the line. It gives the end, without the newlines.
func defRest(s string, i int) (int, bool) {
	sp := skipBytes(s, i, " ")
	t := sp
	if sp < len(s) && s[sp] == '\n' {
		t = skipBytes(s, sp+1, " \t")
	}
	if t > i && t < len(s) {
		for _, c := range titleEnds(s, t, true) {
			if end, ok := lineRestEnd(s, c); ok {
				return end, true
			}
		}
	}
	return lineRestEnd(s, i)
}

// lineRestEnd is ` *(?:\n+|$)` at i: the end before the newlines.
func lineRestEnd(s string, i int) (int, bool) {
	j := skipBytes(s, i, " ")
	return j, j == len(s) || s[j] == '\n'
}

// titleEnds are the ends a link title starting at i may have, in the order
// marked's regular expression tries them. def is a definition's title, whose
// single-quoted form may not hold a blank line.
func titleEnds(s string, i int, def bool) []int {
	switch s[i] {
	case '"', '\'':
		q := s[i]
		if q == '\'' && def {
			c := strings.IndexByte(s[i+1:], '\'')
			if c < 0 || strings.Contains(s[i+1:i+1+c], "\n\n") {
				return nil
			}
			return []int{i + c + 2}
		}
		return quotedEnds(s, i, q)
	case '(':
		if def {
			c := strings.IndexAny(s[i+1:], "()")
			if c < 0 || s[i+1+c] != ')' {
				return nil
			}
			return []int{i + c + 2}
		}
		return quotedEnds(s, i, ')')
	}
	return nil
}

// quotedEnds are the ends of `q(?:\\q?|[^q\\])*q` from i: the first unescaped
// closing character, then each escaped one before it, last first.
func quotedEnds(s string, i int, q byte) []int {
	var escaped []int
	first := -1
	for j := i + 1; j < len(s); j++ {
		if s[j] == '\\' {
			if j+1 < len(s) && s[j+1] == q {
				escaped = append(escaped, j+1)
				j++
			}
			continue
		}
		if s[j] == q {
			first = j
			break
		}
	}
	var ends []int
	if first >= 0 {
		ends = append(ends, first+1)
	}
	for k := len(escaped) - 1; k >= 0; k-- {
		ends = append(ends, escaped[k]+1)
	}
	return ends
}

// matchHTMLBlock is an HTML block of CommonMark's seven kinds, as marked
// reads them: its length, or 0.
func matchHTMLBlock(s string) int {
	i := spacesUpTo(s, 0, 3)
	if i == len(s) || s[i] != '<' {
		return 0
	}
	rest := s[i:]
	lower := strings.ToLower(rest[:min(len(rest), 10)])
	// (1) script, pre, style, textarea: to the closing tag.
	for _, name := range []string{"script", "pre", "style", "textarea"} {
		if strings.HasPrefix(lower, "<"+name) && len(rest) > len(name)+1 {
			j := i + 1 + len(name)
			if r, n := runeAt(s, j); r == '>' || isSpace(r) {
				return toTagClose(s, j+n, "</"+name+">")
			}
		}
	}
	switch {
	case strings.HasPrefix(rest, "<!--"):
		j := i + 4
		switch {
		case strings.HasPrefix(s[j:], ">"):
			j++
		case strings.HasPrefix(s[j:], "->"):
			j += 2
		default:
			c := strings.Index(s[j:], "-->")
			if c < 0 {
				return len(s)
			}
			j += c + 3
		}
		return skipBytes(s, lineEnd(s, j), "\n")
	case strings.HasPrefix(rest, "<?"):
		return toCloser(s, i+2, "?>")
	case strings.HasPrefix(rest, "<![CDATA["):
		return toCloser(s, i+9, "]]>")
	case len(rest) > 2 && rest[1] == '!' && isASCIIAlpha(rest[2]):
		return toCloser(s, i+3, ">")
	}
	if j := blockTagAt(s, i, true); j >= 0 {
		return toBlankLine(s, j)
	}
	// (7) a complete open or closing tag alone on its line.
	j := i + 1
	closing := j < len(s) && s[j] == '/'
	if closing {
		j++
	}
	name := strings.ToLower(s[j:min(len(s), j+8)])
	for _, raw := range []string{"script", "pre", "style", "textarea"} {
		if strings.HasPrefix(name, raw) {
			return 0
		}
	}
	if j == len(s) || !isASCIIAlpha(s[j]) {
		return 0
	}
	for j < len(s) && (isASCIIAlnum(s[j]) || s[j] == '-') {
		j++
	}
	if closing {
		j = skipSpace(s, j)
		if j == len(s) || s[j] != '>' {
			return 0
		}
		j++
	} else if j = tagRest(s, j, false); j < 0 {
		return 0
	}
	if k := skipBytes(s, j, " \t"); k < len(s) && s[k] != '\n' {
		return 0
	}
	return toBlankLine(s, j)
}

// toTagClose is `[\s\S]*?(?:</name>[^\n]*\n*|$)` from i, the name in any case.
func toTagClose(s string, i int, closer string) int {
	c := strings.Index(strings.ToLower(s[i:]), closer)
	if c < 0 {
		return len(s)
	}
	return skipBytes(s, lineEnd(s, i+c+len(closer)), "\n")
}

// toCloser is `[\s\S]*?(?:closer[^\n]*\n*|$)` from i.
func toCloser(s string, i int, closer string) int {
	c := strings.Index(s[i:], closer)
	if c < 0 {
		return len(s)
	}
	return skipBytes(s, lineEnd(s, i+c+len(closer)), "\n")
}

// toBlankLine is `[\s\S]*?(?:(?:\n[ \t]*)+\n|$)` from i: through the first run
// of blank lines, or to the end.
func toBlankLine(s string, i int) int {
	for {
		c := strings.IndexByte(s[i:], '\n')
		if c < 0 {
			return len(s)
		}
		q := i + c
		lastNewline, newlines := q, 1
		for {
			k := skipBytes(s, lastNewline+1, " \t")
			if k == len(s) || s[k] != '\n' {
				break
			}
			lastNewline = k
			newlines++
		}
		if newlines >= 2 {
			return lastNewline + 1
		}
		i = q + 1
	}
}

// tagRest is an open tag's attributes and its end, from just after its name:
// the index after its `>`, or -1. inline is the inline rule, whose spaces may
// be any whitespace and whose quoted values may span lines.
func tagRest(s string, i int, inline bool) int {
	space := func(i int) int {
		if inline {
			return skipSpace(s, i)
		}
		return skipBytes(s, i, " ")
	}
	for {
		j := space(i)
		if j < len(s) && s[j] == '/' {
			j++
		}
		if j < len(s) && s[j] == '>' {
			return j + 1
		}
		k := space(i)
		if k == i || k == len(s) || !(isASCIIAlpha(s[k]) || s[k] == ':' || s[k] == '_') {
			return -1
		}
		k++
		for k < len(s) && (isASCIIAlnum(s[k]) || strings.IndexByte("_.:-", s[k]) >= 0) {
			k++
		}
		if v := attributeValue(s, k, space, inline); v >= 0 {
			k = v
		}
		i = k
	}
}

// attributeValue is `\s*=\s*` and a quoted or unquoted value at i: its end, or -1.
func attributeValue(s string, i int, space func(int) int, inline bool) int {
	j := space(i)
	if j == len(s) || s[j] != '=' {
		return -1
	}
	j = space(j + 1)
	if j == len(s) {
		return -1
	}
	if q := s[j]; q == '"' || q == '\'' {
		c := strings.IndexByte(s[j+1:], q)
		if c < 0 || (!inline && strings.Contains(s[j+1:j+1+c], "\n")) {
			return -1
		}
		return j + c + 2
	}
	k := j
	for k < len(s) {
		r, n := runeAt(s, k)
		if isSpace(r) || strings.ContainsRune("\"'=<>`", r) {
			break
		}
		k += n
	}
	if k == j {
		return -1
	}
	return k
}
