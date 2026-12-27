// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package stream

import (
	"strings"
	"unicode"
)

// How much of a screen leaves the machine as text.
const (
	questionLines, questionBytes = 20, 2 << 10
	screenLines, screenBytes     = 50, 8 << 10
	// questionAbove is how many lines above the selected choice are taken for
	// what the question is about.
	questionAbove = 14
	// questionLineBytes is the most one line of a question takes: a long
	// command is cut in its middle, and never pushes the choices out.
	questionLineBytes = 400
)

// Question is the question waiting on screen with what it is about and its
// choices, as plain text; empty when none is found.
func (s *Screen) Question() string {
	s.mu.Lock()
	lines := s.linesLocked()
	s.mu.Unlock()

	selected := -1
	for i, line := range lines {
		if choiceSelected.MatchString(line) || strings.HasPrefix(line, "❯") && confirming(lines) {
			selected = i
		}
	}
	if selected < 0 {
		return ""
	}
	start := selected
	for start > 0 && selected-start < questionAbove && !dialogTop(lines[start-1]) {
		start--
	}
	block := lines[start:]
	for i := range block {
		block[i] = middleCut(block[i], questionLineBytes)
	}
	return plain(block, questionLines, questionBytes)
}

// Text is what is on screen, as plain text: its last lines when it has more
// than are taken.
func (s *Screen) Text() string {
	s.mu.Lock()
	lines := s.linesLocked()
	s.mu.Unlock()

	end := len(lines)
	for end > 0 && unframed(lines[end-1]) == "" {
		end--
	}
	return plain(lines[max(0, end-screenLines):end], screenLines, screenBytes)
}

// isRule reports whether line only draws: what a dialog is set apart with.
func isRule(line string) bool {
	n := 0
	for _, r := range line {
		if r < 0x2500 || r > 0x257f {
			return false
		}
		n++
	}
	return n >= 8
}

// dialogTop reports whether line is the solid rule a dialog begins under: a
// dashed one only sets a diff apart inside it.
func dialogTop(line string) bool {
	return isRule(line) && !strings.ContainsAny(line, "╌╍┄┅┈┉")
}

// middleCut is line with its middle left out when it is longer than limit.
func middleCut(line string, limit int) string {
	if len(line) <= limit {
		return line
	}
	return strings.ToValidUTF8(line[:limit/2], "") + " … " + strings.ToValidUTF8(line[len(line)-limit/2:], "")
}

// unframed is line without the sides of a box drawn around it.
func unframed(line string) string {
	return strings.TrimSpace(strings.Trim(line, "│┃║ "))
}

// plain joins lines with nothing in them but what prints, blank ones at either
// end and in a row dropped, and keeps the last maxLines and maxBytes of them:
// the end of a screen, and of a question its choices.
func plain(lines []string, maxLines, maxBytes int) string {
	var out []string
	for _, line := range lines {
		line = strings.TrimRight(strings.Map(func(r rune) rune {
			switch {
			case unicode.IsSpace(r):
				return ' '
			case unicode.IsPrint(r):
				return r
			}
			return -1
		}, line), " ")
		if isRule(line) {
			continue
		}
		if unframed(line) == "" {
			if len(out) == 0 || out[len(out)-1] == "" {
				continue
			}
			line = ""
		}
		out = append(out, line)
	}
	if len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	out = out[max(0, len(out)-maxLines):]
	text := strings.TrimLeft(strings.Join(out, "\n"), "\n")
	if len(text) > maxBytes {
		text = strings.ToValidUTF8(text[len(text)-maxBytes:], "")
	}
	return text
}
