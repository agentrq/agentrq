// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mailing

import (
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"github.com/agentrq/agentrq/backend/internal/service/mailhtml"
)

// The footers say why the email came: a service one cannot be switched off,
// news can, at the link after it.
const (
	_footer          = "You get this email because you have an account on this server. It is a service message and goes to every account."
	_newsFooter      = "You get this email because you asked for news about new features. "
	_newsToAllFooter = "You get this email because you have an account on this server. "
)

// footer is that of an email which unsubscribe ends; nil for a service email,
// given "".
func (c *controller) footer(unsubscribe string) mailhtml.Line {
	if unsubscribe == "" {
		return nil
	}
	why := _newsFooter
	if c.newsToAll {
		why = _newsToAllFooter
	}
	if c.newsSender != "" {
		why = strings.TrimSuffix(c.newsSender, ".") + ". " + why
	}
	return mailhtml.Line{{Text: why}, {Text: "Unsubscribe", Href: unsubscribe}}
}

// render is the email of a subject and body to somebody called name, "" for no
// name: its subject, its plain text and its HTML. Both are made from one
// reading, so they say the same. The only links are the ones written there and
// footer's: news has one of its own, and nil is a service email's.
func render(subject, body, name string, footer mailhtml.Line) (title, text, html string) {
	title = filledText(subject, name)
	if footer == nil {
		footer = mailhtml.Line{{Text: _footer}}
	}
	email := mailhtml.Email{Subject: title, Footer: footer}
	var said strings.Builder
	email.Blocks = read(body, name, &said)
	return title, said.String() + "\n-- \n" + plain(email.Footer) + "\n", mailhtml.Render(email)
}

// read is the blocks of body, whose plain text it writes to said, line for
// line, with name in the placeholder's place. What is not one of the few marks
// an admin may use stays as written.
func read(body, name string, said *strings.Builder) []mailhtml.Block {
	var blocks []mailhtml.Block
	// open is whether the last block goes on in the next line.
	open := false
	add := func(kind mailhtml.Kind, line mailhtml.Line) {
		if last := len(blocks) - 1; open && blocks[last].Kind == kind {
			blocks[last].Lines = append(blocks[last].Lines, line)
			return
		}
		blocks = append(blocks, mailhtml.Block{Kind: kind, Lines: []mailhtml.Line{line}})
		open = true
	}
	lines := strings.Split(body, "\n")
	blank := func(i int) bool { return i < 0 || i >= len(lines) || strings.TrimSpace(lines[i]) == "" }
	for i, line := range lines {
		if blank(i) {
			// Items an empty line apart are still one list.
			open = open && blocks[len(blocks)-1].Kind == mailhtml.List
			said.WriteString("\n")
			continue
		}
		words := strings.TrimSpace(line)
		if heading, ok := strings.CutPrefix(words, "## "); ok {
			if !blank(i - 1) {
				said.WriteString("\n")
			}
			open = false
			add(mailhtml.Heading, filled(inline(strings.TrimSpace(heading), false), name))
			open = false
			said.WriteString(plain(blocks[len(blocks)-1].Lines[0]) + "\n")
			continue
		}
		if item, ok := strings.CutPrefix(words, "- "); ok {
			spans := filled(inline(strings.TrimSpace(item), false), name)
			add(mailhtml.List, spans)
			said.WriteString("- " + plain(spans) + "\n")
			continue
		}
		if link, n := labelled(words); n == len(words) && blank(i-1) && blank(i+1) {
			button := filled(mailhtml.Line{link}, name)
			add(mailhtml.Button, button)
			said.WriteString(plain(button) + "\n")
			continue
		}
		spans := filled(inline(line, false), name)
		add(mailhtml.Paragraph, spans)
		said.WriteString(plain(spans) + "\n")
	}
	return blocks
}

// plain is a line as text. A link with a label is the label and its address:
// "label: address" where it ends the line, "label (address)" where the
// sentence goes on.
func plain(line mailhtml.Line) string {
	var out strings.Builder
	for i, s := range line {
		out.WriteString(s.Text)
		switch {
		case s.Href == "" || s.Href == s.Text:
		case goesOn(line[i+1:]):
			out.WriteString(" (" + s.Href + ")")
		default:
			out.WriteString(": " + s.Href)
		}
	}
	return out.String()
}

// goesOn is whether rest has words: a full stop alone ends the line.
func goesOn(rest mailhtml.Line) bool {
	for _, s := range rest {
		if strings.ContainsFunc(s.Text, func(r rune) bool { return !unicode.IsPunct(r) && !unicode.IsSpace(r) }) {
			return true
		}
	}
	return false
}

// inline splits a line at its links and, unless it is bold already, its bold
// runs.
func inline(line string, bold bool) mailhtml.Line {
	var out mailhtml.Line
	from := 0
	for at := 0; at < len(line); {
		var found mailhtml.Line
		n := 1
		switch line[at] {
		case 'h':
			if link := mailhtml.Address(line[at:]); link != "" {
				found, n = mailhtml.Line{{Text: link, Href: link, Bold: bold}}, len(link)
			}
		case '[':
			if link, length := labelled(line[at:]); length > 0 {
				link.Bold = bold
				found, n = mailhtml.Line{link}, length
			}
		case '*':
			n = stars(line[at:])
			if inner := strong(line[at:]); inner != "" && !bold {
				found, n = inline(inner, true), len(inner)+4
			}
		}
		if found != nil {
			if at > from {
				out = append(out, mailhtml.Span{Text: line[from:at], Bold: bold})
			}
			out = append(out, found...)
			from = at + n
		}
		at += n
	}
	if from < len(line) {
		out = append(out, mailhtml.Span{Text: line[from:], Bold: bold})
	}
	return out
}

// stars is how many asterisks text starts with.
func stars(text string) int { return len(text) - len(strings.TrimLeft(text, "*")) }

// strong is what stands between the two asterisks text starts with and the
// next two, "" where they are not a pair around words.
func strong(text string) string {
	if stars(text) != 2 || strings.TrimLeft(text[2:], " \t") != text[2:] {
		return ""
	}
	for at := 2; at < len(text); at++ {
		n := stars(text[at:])
		if n == 2 && !strings.ContainsAny(text[at-1:at], " \t") {
			return text[2:at]
		}
		at += n
	}
	return ""
}

// label is the start of a link with a label, up to its address.
var label = regexp.MustCompile(`^\[([^\[\]]*[^\[\]\s][^\[\]]*)\]\(https?://`)

// labelled is the [label](address) text starts with, and its length: 0 where
// it is not one, or leads anywhere but to an http or https address.
func labelled(text string) (mailhtml.Span, int) {
	m := label.FindStringSubmatch(text)
	if m == nil {
		return mailhtml.Span{}, 0
	}
	from, depth := len(m[1])+3, 0
	for at := from; at < len(text); at++ {
		switch text[at] {
		case ' ', '\t', '<', '>', '"':
			return mailhtml.Span{}, 0
		case '(':
			depth++
		case ')':
			if depth--; depth >= 0 {
				continue
			}
			address := text[from:at]
			if to, err := url.Parse(address); err != nil || to.Host == "" {
				return mailhtml.Span{}, 0
			}
			return mailhtml.Span{Text: plain(inline(strings.TrimSpace(m[1]), false)), Href: address}, at + 1
		}
	}
	return mailhtml.Span{}, 0
}
