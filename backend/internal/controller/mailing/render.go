// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mailing

import (
	_ "embed"
	"html/template"
	"regexp"
	"strings"
)

// The footers say why the email came: a service one cannot be switched off,
// news can, at the link after it.
const (
	_footer     = "You get this email because you have an account on this server. It is a service message and goes to every account."
	_newsFooter = "You get this email because you asked for news about new features. Unsubscribe: "
)

//go:embed mailing.html.tmpl
var mailingHTML string

var htmlTemplate = template.Must(template.New("mailing").Parse(mailingHTML))

// links is a web address as written in a text.
var links = regexp.MustCompile(`https?://[^\s<>"“”‘’«»…。、，．！？；：（）【】「」『』]+`)

// part is a run of a line: text, or a link to Href.
type part struct{ Text, Href string }

// render is the email of a subject and body, in plain text and in HTML. The
// HTML says what the text says: its only links are the addresses written there
// and unsubscribe, which news has and a service email, given "", has not.
func render(subject, body, unsubscribe string) (text, html string) {
	var paragraphs [][][]part
	for _, paragraph := range strings.Split(body, "\n\n") {
		if paragraph = strings.Trim(paragraph, "\n"); paragraph == "" {
			continue
		}
		var lines [][]part
		for _, line := range strings.Split(paragraph, "\n") {
			lines = append(lines, parts(line))
		}
		paragraphs = append(paragraphs, lines)
	}
	footer := []part{{Text: _footer}}
	if unsubscribe != "" {
		footer = []part{{Text: _newsFooter}, {Text: unsubscribe, Href: unsubscribe}}
	}
	said := ""
	for _, p := range footer {
		said += p.Text
	}
	var out strings.Builder
	// It writes to memory, from data the template always takes.
	_ = htmlTemplate.Execute(&out, struct {
		Subject    string
		Footer     []part
		Paragraphs [][][]part
	}{subject, footer, paragraphs})
	return body + "\n\n-- \n" + said + "\n", out.String()
}

// parts splits a line at its web addresses. Punctuation after one is the
// sentence's.
func parts(line string) []part {
	var out []part
	at := 0
	for _, m := range links.FindAllStringIndex(line, -1) {
		link := line[m[0]:m[1]]
		for {
			trimmed := strings.TrimRight(link, ".,;:!?'")
			// A closing bracket with no opening one is the sentence's.
			for _, pair := range []string{"()", "[]", "{}"} {
				open, shut := pair[:1], pair[1:]
				if strings.HasSuffix(trimmed, shut) && strings.Count(trimmed, shut) > strings.Count(trimmed, open) {
					trimmed = strings.TrimSuffix(trimmed, shut)
				}
			}
			if trimmed == link {
				break
			}
			link = trimmed
		}
		if m[0] > at {
			out = append(out, part{Text: line[at:m[0]]})
		}
		out = append(out, part{Text: link, Href: link})
		at = m[0] + len(link)
	}
	if at < len(line) {
		out = append(out, part{Text: line[at:]})
	}
	return out
}
