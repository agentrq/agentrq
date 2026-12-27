// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package toolinput reads what a permission card asks to run, for the places
// outside the app that show it. The web app reads it the same way
// (frontend/src/composables/useToolInput.js); testdata/cases.json tests both.
package toolinput

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

const (
	maxTool  = 128
	maxAgent = 300
	// maxMarks is how many combining marks one letter keeps: written languages
	// need no more, and many are drawn over the lines around them.
	maxMarks = 4
	// columns is where a line is taken to wrap.
	columns = 80
)

// Input is a tool call as a person is shown it. No text of it holds a character
// that cannot be seen: each is written out, as ⟨U+200B⟩.
type Input struct {
	Tool  string `json:"tool"`
	Label string `json:"label"` // what Main is
	Main  string `json:"main"`  // the command, the path or the address
	Args  string `json:"args"`  // every other argument, one a line, as JSON
	Agent string `json:"agent"` // the agent's own words, never what will run
	// Whole is false when the agent sent no input, or less than all of it: what
	// runs is not known here then.
	Whole bool `json:"whole"`
}

// mainFields are the arguments shown as they are, the first found alone.
var mainFields = []struct{ name, label string }{
	{"command", "Command"},
	{"file_path", "File"}, {"filePath", "File"}, {"notebook_path", "File"}, {"path", "File"},
	{"url", "Address"},
}

// elided is what Claude Code writes for what it left out ("⋯ 40 code points
// elided ⋯" and others like it), or for a value it cannot write.
var elided = regexp.MustCompile(`⋯[^⋯]*elided|\(value unserializable\)`)

// cutJSON is how text that is JSON starts, or a string of it that never ends.
// Much of what a shell takes starts with a bracket or a quote too, but a space
// follows its bracket.
var cutJSON = regexp.MustCompile(`^\{\s*("|$)|^(\[(\n\s*)?)+(["{\d]|$)|^"(\\.|[^"\\])*\\?$`)

var plainKey = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

// rightToLeft are runs of the letters that are written right to left, as
// frontend/src/components/CodeText.js has them.
var rightToLeft = regexp.MustCompile(`[\x{0590}-\x{08FF}\x{FB1D}-\x{FDFF}\x{FE70}-\x{FEFF}\x{10800}-\x{10FFF}\x{1E800}-\x{1EFFF}]+`)

type argument struct {
	name string
	raw  json.RawMessage
}

// Read is what tool will be given: preview, the arguments as the agent sent them.
func Read(tool, description, preview string) Input {
	in := Input{Agent: oneLine(description), Whole: !elided.MatchString(preview)}
	name, nameWhole := shorten(oneLine(tool), maxTool)
	in.Tool, in.Whole = name, in.Whole && nameWhole
	if in.Agent == oneLine(tool) {
		in.Agent = ""
	}
	// ran is Main as the agent sent it.
	var ran string
	args, isObject := arguments(preview)
	// Only what a shell takes as blank is cut off: a no-break space at the end of
	// a file name is a part of it, and is written out.
	switch preview = strings.Trim(preview, blanks); {
	case isObject && len(args) == 0, preview == "", preview == "null":
		in.Whole = false
	case !isObject:
		in.Label, in.Main, ran = "Input", Visible(preview), preview
		if !json.Valid([]byte(preview)) && (strings.HasSuffix(preview, "…") || cutJSON.MatchString(preview)) {
			in.Whole = false
		}
	default:
		ran = in.fill(args, description)
	}
	// An agent may give what runs as its words, or in them ("shell · …"): joined
	// into one line, a comment in it would seem to cover what follows.
	if in.Agent == in.Main || in.Agent != "" && (in.Agent == oneLine(ran) || holds(in.Agent, ran)) {
		in.Agent = ""
	}
	in.Agent, _ = shorten(in.Agent, maxAgent)
	return in
}

// blanks are what a shell takes as blank at an end.
const blanks = " \t\r\n"

// holds reports whether words hold a command of several lines, joined into one.
func holds(words, ran string) bool {
	return strings.Contains(strings.Trim(ran, blanks), "\n") && strings.Contains(words, oneLine(ran))
}

// fill answers what Main shows as it was sent.
func (in *Input) fill(args []argument, description string) (ran string) {
	shown := -1
	for _, f := range mainFields {
		for i, a := range args {
			var s string
			if shown < 0 && a.name == f.name && json.Unmarshal(a.raw, &s) == nil && s != "" {
				shown, in.Label, in.Main, ran = i, f.label, Visible(s), s
			}
		}
	}
	var lines []string
	for i, a := range args {
		var s string
		isText := json.Unmarshal(a.raw, &s) == nil && a.raw[0] == '"'
		// Shown in full as the agent's words.
		// Words that hold the command among others are not shown as words, so
		// here they stay.
		repeated := isText && a.name == "description" && s == description && in.Agent != "" && len([]rune(in.Agent)) <= maxAgent &&
			(in.Agent == oneLine(ran) || !holds(in.Agent, ran))
		if i == shown || repeated {
			continue
		}
		name, value := a.name, string(a.raw)
		if !plainKey.MatchString(name) {
			name = quote(name)
		}
		if isText {
			value = quote(s)
		}
		lines = append(lines, Visible(name+": "+value))
	}
	in.Args = strings.Join(lines, "\n")
	if in.Main == "" && len(lines) == 0 {
		in.Args = Visible("description: " + quote(description)) // the only argument
	}
	return ran
}

// arguments are a JSON object's members in their order; false when s is not one,
// or names one twice: which of the two the tool takes is not known here.
func arguments(s string) ([]argument, bool) {
	if !json.Valid([]byte(s)) {
		return nil, false
	}
	d := json.NewDecoder(strings.NewReader(s))
	if open, _ := d.Token(); open != json.Delim('{') {
		return nil, false
	}
	var args []argument
	seen := map[string]bool{}
	for d.More() {
		token, _ := d.Token()
		name := fmt.Sprint(token)
		if seen[name] {
			return nil, false
		}
		seen[name] = true
		var raw json.RawMessage
		_ = d.Decode(&raw)
		var line bytes.Buffer
		_ = json.Compact(&line, raw)
		args = append(args, argument{name, line.Bytes()})
	}
	return args, true
}

func quote(s string) string {
	var b strings.Builder
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	_ = e.Encode(s)
	return strings.TrimSuffix(b.String(), "\n")
}

// Visible writes out every character of s that a person could not see, or that
// changes how the others are shown. Line breaks and tabs stay.
func Visible(s string) string {
	var b strings.Builder
	marks := 0
	for _, r := range s {
		if unicode.Is(unicode.M, r) {
			marks++
		} else {
			marks = 0
		}
		if marks > maxMarks {
			fmt.Fprintf(&b, "⟨U+%04X⟩", r)
		} else if r == ' ' || r == '\n' || r == '\t' || unicode.In(r, unicode.L, unicode.M, unicode.N, unicode.P, unicode.S) && !blank(r) {
			b.WriteRune(r)
		} else {
			fmt.Fprintf(&b, "⟨U+%04X⟩", r)
		}
	}
	return b.String()
}

// blank are the letters, marks and symbols that show nothing.
func blank(r rune) bool {
	switch {
	case r == 0x034F, r == 0x115F, r == 0x1160, r == 0x17B4, r == 0x17B5, r == 0x2800, r == 0x3164, r == 0xFFA0,
		r >= 0x180B && r <= 0x180F, r >= 0xFE00 && r <= 0xFE0F, r >= 0xE0100 && r <= 0xE01EF:
		return true
	}
	return false
}

func oneLine(s string) string {
	return Visible(strings.Join(strings.FieldsFunc(s, func(r rune) bool { return r == ' ' || r == '\n' || r == '\t' }), " "))
}

func shorten(s string, most int) (string, bool) {
	if r := []rune(s); len(r) > most {
		return string(r[:most]) + "…", false
	}
	return s, true
}

// Cut fits s in rows lines: its beginning and its end, with how much is left out
// between them. false says that it is not all of s.
func Cut(s string, rows int) (string, bool) {
	r := []rune(s)
	if fitting(len(r), rows, func(i int) rune { return r[i] }) == len(r) {
		return s, true
	}
	head := fitting(len(r), rows/2, func(i int) rune { return r[i] })
	tail := len(r) - fitting(len(r), rows/2, func(i int) rune { return r[len(r)-1-i] })
	return fmt.Sprintf("%s\n… %s …\n%s", string(r[:head]), leftOut(r, head, tail), string(r[tail:])), false
}

// leftOut says how much of r is between head and tail: lines where the cut falls
// between lines, characters within one, and both where it goes through one.
func leftOut(r []rune, head, tail int) string {
	breaks := 0
	for _, c := range r[head:tail] {
		if c == '\n' {
			breaks++
		}
	}
	chars := tail - head
	if breaks == 0 {
		return counted(chars, "more character")
	}
	// A break at either end closes a line that is shown.
	lines, ends := breaks+1, 0
	for _, i := range []int{head, tail - 1} {
		if r[i] == '\n' {
			lines, ends = lines-1, ends+1
		}
	}
	if ends == 2 {
		return counted(lines, "more line")
	}
	return counted(lines, "more line") + ", " + counted(chars-ends, "character")
}

func counted(n int, unit string) string {
	if n != 1 {
		unit += "s"
	}
	return thousands(n) + " " + unit
}

// Glance is what runs, for where there is little room: its first line, at most
// most characters of it, how many lines follow, and that the agent sent only a
// part when it did. "" when nothing was sent.
func Glance(in Input, most int) string {
	lines := strings.Split(cmp.Or(in.Main, in.Args), "\n")
	for len(lines) > 0 && blankLine(lines[0]) {
		lines = lines[1:]
	}
	for len(lines) > 0 && blankLine(lines[len(lines)-1]) {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 0 {
		return ""
	}
	first, _ := shorten(strings.TrimSpace(lines[0]), most)
	// Each right to left word alone, or two of them are drawn in each other's
	// place: "cp a b" reading as "cp b a".
	first = rightToLeft.ReplaceAllString(first, "\u2068$0\u2069")
	if more := len(lines) - 1; more > 0 {
		first += " (and " + counted(more, "more line") + ")"
	}
	if !in.Whole {
		first += " (not all of it)"
	}
	return first
}

// blankLine reports whether a line shows nothing but a Windows line end.
func blankLine(s string) bool {
	return strings.TrimSpace(strings.TrimSuffix(s, "⟨U+000D⟩")) == ""
}

// fitting is how many of n characters fit in rows lines.
func fitting(n, rows int, at func(int) rune) int {
	row, column := 1, 0
	for i := range n {
		if at(i) == '\n' {
			row, column = row+1, 0
		} else if column++; column > columns {
			row, column = row+1, 1
		}
		if row > rows {
			return i
		}
	}
	return n
}

func thousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// OfCard is Read for a permission card's metadata, under the names of its time.
func OfCard(metadata any) Input {
	var m struct {
		ToolName, Tool, Description, InputPreview, Args string
		ToolName2                                       string `json:"tool_name"`
		InputPreview2                                   string `json:"input_preview"`
	}
	b, _ := json.Marshal(metadata)
	_ = json.Unmarshal(b, &m)
	return Read(cmp.Or(m.ToolName, m.ToolName2, m.Tool), m.Description, cmp.Or(m.InputPreview, m.InputPreview2, m.Args))
}
