// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package mailhtml is the look of the server's emails: one column that reads
// on a phone and in Outlook, light and dark, and loads nothing from a server.
package mailhtml

import (
	_ "embed"
	"html/template"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Name is the header's, the name the web app shows for every server.
const Name = "AgentRQ"

// _maxPreview is as much of an email as an inbox shows beside its subject, and
// _minPreview what says something: less goes on with the next paragraph.
const (
	_maxPreview = 140
	_minPreview = 40
)

// Kind is what a block is.
type Kind string

const (
	Paragraph Kind = "paragraph"
	Heading   Kind = "heading"
	// List has an item on each line.
	List Kind = "list"
	// Button is the one span of its one line, a link.
	Button Kind = "button"
)

// Span is a run of a line: text, or a link to Href, an http or https address.
type Span struct {
	Text, Href string
	Bold       bool
}

// Line is one line of a block.
type Line []Span

// Block is a part of an email, from top to bottom.
type Block struct {
	Kind  Kind
	Lines []Line
}

// Email is what an email says. Its text is shown as text, whatever is in it.
type Email struct {
	Subject string
	Blocks  []Block
	Footer  Line
}

//go:embed mailhtml.html.tmpl
var source string

var layout = template.Must(template.New("mailhtml").Funcs(template.FuncMap{
	// The template drops comments, and Outlook's own instructions are ones.
	"outlook": func(html string) template.HTML { return template.HTML("<!--[if mso]>" + html + "<![endif]-->") },
}).Parse(source))

// Render is the email as an HTML document.
func Render(e Email) string {
	var out strings.Builder
	// It writes to memory, from data the template always takes.
	_ = layout.Execute(&out, struct {
		Email
		Name, Preview string
		// Filler keeps an inbox from showing what follows a short preview.
		Filler []struct{}
	}{e, Name, preview(e), make([]struct{}, _maxPreview/2)})
	return out.String()
}

// preview is what the email says first, on one line: its first paragraph, with
// what follows where it is short or ends with a colon. A greeting is left out, and so is what the
// subject beside it says already, unless there is nothing else.
func preview(e Email) string {
	blocks := e.Blocks
	if len(blocks) > 1 && isGreeting(blocks[0]) {
		blocks = blocks[1:]
	}
	if len(blocks) > 1 && inSubject(blocks[0], e.Subject) {
		blocks = blocks[1:]
	}
	said := ""
	for _, b := range blocks {
		if b.Kind == Paragraph && utf8.RuneCountInString(said) < _minPreview || strings.HasSuffix(said, ":") {
			said = strings.TrimSpace(said + " " + words(b))
		}
	}
	if said == "" && len(blocks) > 0 {
		said = words(blocks[0])
	}
	runes := []rune(said)
	if len(runes) <= _maxPreview {
		return said
	}
	return strings.TrimSpace(string(runes[:_maxPreview-1])) + "…"
}

// isGreeting is whether b is one short line that ends with a comma: "Hi Ada,".
func isGreeting(b Block) bool {
	said := words(b)
	return b.Kind == Paragraph && len(b.Lines) == 1 && utf8.RuneCountInString(said) < _minPreview &&
		(strings.HasSuffix(said, ",") || strings.HasSuffix(said, "，"))
}

// inSubject is whether b is one line, "Workspace: Garden", whose value the
// subject has too.
func inSubject(b Block, subject string) bool {
	_, value, found := strings.Cut(words(b), ": ")
	return found && b.Kind == Paragraph && len(b.Lines) == 1 && strings.Contains(subject, "["+value+"]")
}

// words is what a block says, on one line.
func words(b Block) string {
	var said strings.Builder
	for _, line := range b.Lines {
		for _, s := range line {
			said.WriteString(s.Text)
		}
		said.WriteString(" ")
	}
	return strings.Join(strings.Fields(said.String()), " ")
}

// address is a web address as written in a text.
var address = regexp.MustCompile(`^https?://[\p{L}\p{N}\[][^\s<>"“”‘’«»…。、，．！？；：（）【】「」『』]+`)

// Address is the web address text starts with, "" for none. Punctuation after
// one is the sentence's.
func Address(text string) string {
	link := address.FindString(text)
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
			return link
		}
		link = trimmed
	}
}
