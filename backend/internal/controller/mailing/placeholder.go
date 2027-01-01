// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mailing

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/mailhtml"
)

// Placeholder stands for the first name of whoever gets the email. It is
// filled in once the text has been read, so a name is never read for marks.
const Placeholder = "{{name}}"

const (
	// _commas goes with a name: "Thanks, Ada!".
	_commas = ",，、"
	// _after is what may follow a name that starts a sentence, and _before what
	// ends the one before it.
	_after  = _commas + ";:!?.；：！？。-–— \t"
	_before = ".!?:;…。！？：；-–—(（¿¡“«"
)

// unknown is anything else that reads as a placeholder, {name} too.
var unknown = regexp.MustCompile(`(?i)\{\{[^{}\n]{0,40}\}{0,2}|\{ *name *\}{1,2}`)

func usesName(rq entity.MailingText) bool {
	return strings.Contains(rq.Subject, Placeholder) || strings.Contains(rq.Body, Placeholder)
}

// misplaced is why the placeholders of a text cannot be filled in for
// everyone, "" where they can.
func misplaced(rq entity.MailingText) string {
	for _, text := range []string{rq.Subject, rq.Body} {
		if why := unknownIn(text); why != "" {
			return why
		}
	}
	lines := []mailhtml.Line{{{Text: rq.Subject}}}
	for _, block := range read(rq.Body, Placeholder, &strings.Builder{}) {
		lines = append(lines, block.Lines...)
	}
	for _, line := range lines {
		if why := misplacedIn(line); why != "" {
			return why
		}
	}
	return ""
}

// unknownIn is why text has a placeholder that is not known, "" without one.
func unknownIn(text string) string {
	// A NUL, which is in no placeholder, so no two halves join to another one.
	if found := unknown.FindString(strings.ReplaceAll(text, Placeholder, "\x00")); found != "" {
		return found + " is not known. The only placeholder is " + Placeholder + ", the recipient's first name."
	}
	return ""
}

func misplacedIn(line mailhtml.Line) string {
	if slices.ContainsFunc(line, func(s mailhtml.Span) bool { return strings.Contains(s.Href, Placeholder) }) {
		return Placeholder + " cannot be part of a web address."
	}
	said := spoken(line)
	if !strings.Contains(said, Placeholder) {
		return ""
	}
	for _, after := range strings.Split(said, Placeholder)[1:] {
		mark, n := utf8.DecodeRuneInString(after)
		if next, _ := utf8.DecodeRuneInString(after[n:]); strings.ContainsRune("'’", mark) && unicode.IsLetter(next) {
			return Placeholder + " cannot have an ending such as 's: an account without a name would get only the ending."
		}
	}
	without := filled(line, "")
	empty := func(s mailhtml.Span) bool { return s.Href != "" && !goesOn(mailhtml.Line{s}) }
	if !goesOn(without) || slices.ContainsFunc(without, empty) {
		return "Write more beside " + Placeholder + ", as in “Hi " + Placeholder + ",”: an account without a name would get nothing there."
	}
	return ""
}

// filled is line with name in the placeholder's place. With no name, what
// stood around it closes up: "Hi {{name}}," is "Hi,".
func filled(line mailhtml.Line, name string) mailhtml.Line {
	line = slices.Clone(line)
	for i := 0; i < len(line); {
		before, after, found := strings.Cut(line[i].Text, Placeholder)
		// The text of a bare address is the address.
		if !found || line[i].Text == line[i].Href {
			i++
			continue
		}
		if name != "" {
			line[i].Text = strings.ReplaceAll(line[i].Text, Placeholder, name)
			i++
			continue
		}
		left, right := slices.Clone(line[:i+1]), slices.Clone(line[i:])
		left[i].Text, right[0].Text = before, after
		closeUp(left, right)
		left[i].Text += right[0].Text
		line = append(left, right[1:]...)
	}
	return line
}

// filledText is filled for a text of one line with no marks.
func filledText(text, name string) string {
	return filled(mailhtml.Line{{Text: text}}, name)[0].Text
}

// FillIn is text, plain and with no marks, with the first name of full in its
// placeholders. Its error says to who wrote the text why they can't be filled
// in, whatever the name.
func FillIn(text, full string) (string, error) {
	why := unknownIn(text)
	name := firstName(full)
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i, line := range lines {
		words := strings.TrimLeft(line, " \t")
		spans := mailhtml.Addresses(words)
		if why == "" {
			why = misplacedIn(spans)
		}
		lines[i] = line[:len(line)-len(words)] + spoken(filled(spans, name))
	}
	if why != "" {
		return "", &entity.MailingError{Message: why}
	}
	return strings.Join(lines, "\n"), nil
}

// closeUp takes the gap and the comma of a name that is not there from the end
// of left and the start of right.
func closeUp(left, right mailhtml.Line) {
	said := strings.TrimRightFunc(spoken(left), unicode.IsSpace)
	if last, _ := utf8.DecodeLastRuneInString(said); said == "" || strings.ContainsRune(_before, last) {
		// It started a sentence, and the next word does now.
		trimStart(right, _after)
		if spoken(right) == "" {
			trimEnd(left, " \t")
			return
		}
		first := slices.IndexFunc(right, func(s mailhtml.Span) bool { return s.Text != "" })
		if right[first].Text != right[first].Href {
			right[first].Text = capital(right[first].Text)
		}
		return
	}
	trimEnd(left, " \t")
	next, _ := utf8.DecodeRuneInString(spoken(right))
	if strings.TrimSpace(spoken(right)) == "" || unicode.IsPunct(next) {
		trimEnd(left, _commas)
	}
}

// spoken is the text of line.
func spoken(line mailhtml.Line) string {
	said := ""
	for _, s := range line {
		said += s.Text
	}
	return said
}

func trimStart(line mailhtml.Line, cut string) {
	for i := range line {
		if line[i].Text = strings.TrimLeft(line[i].Text, cut); line[i].Text != "" {
			return
		}
	}
}

func trimEnd(line mailhtml.Line, cut string) {
	for i := range slices.Backward(line) {
		if line[i].Text = strings.TrimRight(line[i].Text, cut); line[i].Text != "" {
			return
		}
	}
}
