// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package msglinks

import "strings"

// Lists and blockquotes, whose items and lines marked lexes again as blocks
// of their own.

// firstLine is `s.split('\n', 1)[0]`.
func firstLine(s string) string { return s[:lineEnd(s, 0)] }

// from is `s.substring(n)`.
func from(s string, n int) string {
	if n >= len(s) {
		return ""
	}
	return s[max(n, 0):]
}

// upTo is `s.substring(0, n)`.
func upTo(s string, n int) string {
	return s[:min(max(n, 0), len(s))]
}

// listMarker is a list item's start: up to three spaces and its marker, and
// the rest of its line with the newline. ordered items take any number with
// the delimiter given; others take marker itself.
func listMarker(s string, ordered bool, marker byte) (string, string, bool) {
	i := spacesUpTo(s, 0, 3)
	var j int
	if ordered {
		n := 0
		for i+n < len(s) && isASCIIDigit(s[i+n]) {
			n++
		}
		if n == 0 || n > 9 || i+n == len(s) || s[i+n] != marker {
			return "", "", false
		}
		j = i + n + 1
	} else {
		if i == len(s) || s[i] != marker {
			return "", "", false
		}
		j = i + 1
	}
	if j < len(s) && s[j] != '\n' && s[j] != ' ' && s[j] != '\t' {
		return "", "", false
	}
	e := lineEnd(s, j)
	if e < len(s) {
		e++
	}
	return s[:j], s[j:e], true
}

// listStart is `^( {0,3}bullet)([ \t][^\n]*?)?(?:\n|$)`: the marker, trimmed.
func listStart(s string) (string, bool) {
	i := spacesUpTo(s, 0, 3)
	b := bulletAt(s, i, true)
	if b < 0 || (b < len(s) && s[b] != '\n' && s[b] != ' ' && s[b] != '\t') {
		return "", false
	}
	return s[i:b], true
}

// lineStartsWith is `^ {0,n}` followed by what at.
func lineStartsWith(line string, n int, at func(string, int) bool) bool {
	return at(line, spacesUpTo(line, 0, n))
}

func fenceOpener(s string, i int) bool {
	return strings.HasPrefix(s[i:], "```") || strings.HasPrefix(s[i:], "~~~")
}

func hashAt(s string, i int) bool { return i < len(s) && s[i] == '#' }

func quoteAt(s string, i int) bool { return i < len(s) && s[i] == '>' }

// htmlOpenerAt is `<(?:[a-z].*>|!--)`, in any case.
func htmlOpenerAt(s string, i int) bool {
	if strings.HasPrefix(s[i:], "<!--") {
		return true
	}
	return i+1 < len(s) && s[i] == '<' && isASCIIAlpha(s[i+1]) && strings.IndexByte(s[i+2:dotEnd(s, i+2)], '>') >= 0
}

func bulletLineAt(s string, i int) bool {
	b := bulletAt(s, i, true)
	return b >= 0 && (b == len(s) || s[b] == ' ' || s[b] == '\t' || s[b] == '\n')
}

func (l *lexer) list(src string) *block {
	bull, ok := listStart(src)
	if !ok || l.nested > l.nestBudget {
		return nil
	}
	ordered := len(bull) > 1
	marker := bull[len(bull)-1]
	type listItem struct{ text string }
	var items []*listItem
	var listRaw strings.Builder
	for src != "" {
		endEarly := false
		c1, c2, ok := listMarker(src, ordered, marker)
		if !ok || matchHr(src, 3, true) >= 0 {
			break
		}
		var raw, contents strings.Builder
		raw.WriteString(c1 + c2)
		src = src[len(c1)+len(c2):]
		line := expandTabs(firstLine(c2), len(c1))
		nextLine := firstLine(src)
		blankLine := isBlank(line)
		indent := 0
		if blankLine {
			indent = len(c1) + 1
		} else {
			indent = firstNonSpace(line)
			if indent > 4 {
				indent = 1
			}
			contents.WriteString(sliceUnits(line, indent))
			indent += len(c1)
		}
		if blankLine && isBlankLine(nextLine) {
			raw.WriteString(nextLine + "\n")
			src = from(src, len(nextLine)+1)
			endEarly = true
		}
		if !endEarly {
			n := min(max(indent-1, 0), 3)
			for src != "" {
				rawLine := firstLine(src)
				nextLine = rawLine
				withoutTabs := strings.ReplaceAll(nextLine, "\t", "    ")
				if lineStartsWith(nextLine, n, fenceOpener) || lineStartsWith(nextLine, n, hashAt) ||
					lineStartsWith(nextLine, n, htmlOpenerAt) || lineStartsWith(nextLine, n, quoteAt) ||
					lineStartsWith(nextLine, n, bulletLineAt) || matchHr(nextLine, n, false) >= 0 {
					break
				}
				if firstNonSpace(withoutTabs) >= indent || isBlank(nextLine) {
					contents.WriteString("\n" + sliceUnits(withoutTabs, indent))
				} else {
					if blankLine || firstNonSpace(strings.ReplaceAll(line, "\t", "    ")) >= 4 ||
						lineStartsWith(line, n, fenceOpener) || lineStartsWith(line, n, hashAt) || matchHr(line, n, false) >= 0 {
						break
					}
					contents.WriteString("\n" + nextLine)
				}
				blankLine = isBlank(nextLine)
				raw.WriteString(rawLine + "\n")
				src = from(src, len(rawLine)+1)
				line = sliceUnits(withoutTabs, indent)
			}
		}
		items = append(items, &listItem{text: contents.String()})
		listRaw.WriteString(raw.String())
	}
	// The list rule matched, so its first item does too.
	lastItem := items[len(items)-1]
	lastItem.text = jsTrimEnd(lastItem.text)
	t := &block{kind: blockList, raw: jsTrimEnd(listRaw.String())}
	l.nested += len(t.raw)
	tasks := make([]bool, len(items))
	for i, it := range items {
		l.top = false
		tokens := l.blockTokens(it.text, nil, false)
		t.children = append(t.children, &block{kind: blockListItem, children: tokens})
		tasks[i] = isTaskItem(it.text) && len(tokens) > 0 &&
			(tokens[0].kind == blockText || tokens[0].kind == blockParagraph)
	}
	// marked looks for each task's text from the end of the queue; the texts
	// it passed did not match and have not changed, so the next look starts
	// where the last one stopped.
	next := len(l.queue) - 1
	for _, task := range tasks {
		if !task {
			continue
		}
		for ; next >= 0; next-- {
			if src := l.queue[next].text(); isTaskItem(src) {
				l.queue[next].src = trimTaskBox(src)
				break
			}
		}
	}
	return t
}

// isTaskItem is `^\[[ xX]\] +\S`.
func isTaskItem(s string) bool {
	if len(s) < 4 || s[0] != '[' || (s[1] != ' ' && s[1] != 'x' && s[1] != 'X') || s[2] != ']' || s[3] != ' ' {
		return false
	}
	j := skipBytes(s, 3, " ")
	return j < len(s) && spaceAt(s, j) == 0
}

// trimTaskBox is `.replace(/^\[[ xX]\] +/, ”)`.
func trimTaskBox(s string) string { return s[skipBytes(s, 3, " "):] }

// matchBlockquote is `^( {0,3}> ?(paragraph|[^\n]*)(?:\n|$))+`: its length.
func matchBlockquote(s string) int {
	i, end := 0, 0
	for i < len(s) {
		j := spacesUpTo(s, i, 3)
		if j == len(s) || s[j] != '>' {
			break
		}
		j++
		if j < len(s) && s[j] == ' ' {
			j++
		}
		if j < len(s) && s[j] != '\n' {
			j = paragraphEnd(s, j, false)
		}
		if j < len(s) {
			j++
		}
		i, end = j, j
	}
	return end
}

func quoteLine(line string) bool { return lineStartsWith(line, 3, quoteAt) }

// unquote is `.replace(/^ {0,3}>[ \t]?/gm, ”)`.
func unquote(s string) string {
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		if j := spacesUpTo(line, 0, 3); j < len(line) && line[j] == '>' {
			j++
			if j < len(line) && (line[j] == ' ' || line[j] == '\t') {
				j++
			}
			lines[i] = line[j:]
		}
	}
	return strings.Join(lines, "\n")
}

// indentSetext is `.replace(/\n {0,3}((?:=+|-+) *)(?=\n|$)/g, '\n    $1')`,
// so a lazy line cannot underline the quote's text.
func indentSetext(s string) string {
	lines := strings.Split(s, "\n")
	for i := 1; i < len(lines); i++ {
		line := lines[i]
		j := spacesUpTo(line, 0, 3)
		if j < len(line) && (line[j] == '=' || line[j] == '-') {
			k := j + countByte(line, j, line[j])
			if skipBytes(line, k, " ") == len(line) {
				lines[i] = "    " + line[j:]
			}
		}
	}
	return strings.Join(lines, "\n")
}

func (l *lexer) blockquote(src string) *block {
	n := matchBlockquote(src)
	if n == 0 || l.nested > l.nestBudget {
		return nil
	}
	l.nested += n
	lines := strings.Split(rtrim(src[:n], '\n'), "\n")
	var raw, text strings.Builder
	join := func(b *strings.Builder, s string) {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(s)
	}
	reset := func(b *strings.Builder, s string) {
		b.Reset()
		b.WriteString(s)
	}
	var tokens []*block
	for len(lines) > 0 {
		inQuote := false
		var current []string
		i := 0
		for ; i < len(lines); i++ {
			if quoteLine(lines[i]) {
				current = append(current, lines[i])
				inQuote = true
			} else if !inQuote {
				current = append(current, lines[i])
			} else {
				break
			}
		}
		lines = lines[i:]
		currentRaw := strings.Join(current, "\n")
		currentText := unquote(indentSetext(currentRaw))
		join(&raw, currentRaw)
		join(&text, currentText)
		top := l.top
		l.top = true
		tokens = l.blockTokens(currentText, tokens, true)
		l.top = top
		if len(lines) == 0 {
			break
		}
		// A quote of only blank lines, or of a repeated definition, leaves no
		// token: marked reads on.
		if len(tokens) == 0 {
			continue
		}
		last := tokens[len(tokens)-1]
		if last.kind == blockQuote {
			continuation := strings.Join(lines, "\n")
			if next := l.blockquote(last.fullRaw() + "\n" + unquote(continuation)); next != nil {
				tokens[len(tokens)-1] = next
				raw.WriteString("\n" + continuation)
				reset(&text, upTo(text.String(), text.Len()-len(last.text))+next.text)
			}
			break
		}
		if last.kind != blockList {
			if last.kind == blockCode {
				break
			}
			continue
		}
		lastRaw := last.fullRaw()
		newText := lastRaw + "\n" + strings.Join(lines, "\n")
		next := l.list(newText)
		lines = nil
		if next != nil {
			tokens[len(tokens)-1] = next
			reset(&raw, upTo(raw.String(), raw.Len()-len(lastRaw))+next.raw)
			reset(&text, upTo(text.String(), text.Len()-len(lastRaw))+next.raw)
			lines = strings.Split(from(newText, len(next.raw)), "\n")
		}
	}
	return &block{kind: blockQuote, raw: raw.String(), text: text.String(), children: tokens}
}
