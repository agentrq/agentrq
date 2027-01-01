// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mailhtml

import (
	"strings"
	"unicode/utf8"
)

const (
	// _maxLabel is the longest label a button takes: more is a sentence.
	_maxLabel = 40
	// _maxHTML is under the 102 KB at which Gmail cuts an email off.
	_maxHTML = 90_000
)

// OfText is a plain text email as an HTML document, "" for one too long to be
// shown whole. Its words may be an agent's or another person's, so no mark in
// them means anything: only web addresses become links, and the last paragraph
// that is just "Label: address", with an address of the app at baseURL, a
// button. The server writes its own link after the words of others. footer is
// small, under it.
func OfText(subject, body, baseURL string, footer ...Span) string {
	email := Email{Subject: strings.TrimPrefix(subject, "["+Name+"] "), Footer: footer}
	button := -1
	open := false
	for _, line := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			open = false
			continue
		}
		if !open {
			email.Blocks = append(email.Blocks, Block{Kind: Paragraph})
			open = true
		}
		last := &email.Blocks[len(email.Blocks)-1]
		last.Lines = append(last.Lines, Addresses(line))
	}
	for i, b := range email.Blocks {
		if len(b.Lines) == 1 && isAppLink(b.Lines[0], baseURL) {
			button = i
		}
	}
	if button >= 0 {
		line := email.Blocks[button].Lines[0]
		link := Span{Text: label(line), Href: line[1].Href}
		email.Blocks[button] = Block{Kind: Button, Lines: []Line{{link}}}
	}
	if html := Render(email); len(html) <= _maxHTML {
		return html
	}
	return ""
}

// isAppLink is whether line is a short label and an address of the app.
func isAppLink(line Line, baseURL string) bool {
	if len(line) != 2 || !strings.HasSuffix(line[0].Text, ": ") {
		return false
	}
	n := utf8.RuneCountInString(label(line))
	return n > 0 && n <= _maxLabel && baseURL != "" && strings.HasPrefix(line[1].Href, strings.TrimSuffix(baseURL, "/")+"/")
}

func label(line Line) string {
	return strings.Trim(strings.TrimSuffix(line[0].Text, ": "), " \t\u00a0")
}

// Addresses splits a line at its web addresses. Its indent stays, which HTML
// would drop.
func Addresses(line string) Line {
	words := strings.TrimLeft(line, " \t")
	indent := strings.ReplaceAll(line[:len(line)-len(words)], "\t", "    ")
	line = strings.ReplaceAll(indent, " ", "\u00a0") + words
	var out Line
	from := 0
	for at := 0; at < len(line); at++ {
		if line[at] != 'h' {
			continue
		}
		link := Address(line[at:])
		if link == "" {
			continue
		}
		if at > from {
			out = append(out, Span{Text: line[from:at]})
		}
		out = append(out, Span{Text: link, Href: link})
		from = at + len(link)
		at = from - 1
	}
	if from < len(line) {
		out = append(out, Span{Text: line[from:]})
	}
	return out
}
