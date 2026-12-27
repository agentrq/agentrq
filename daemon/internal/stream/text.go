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
	for start > 0 && selected-start < questionAbove && !isRule(lines[start-1]) {
		start--
	}
	return plain(lines[start:], questionLines, questionBytes, false)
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
	return plain(lines[max(0, end-screenLines):end], screenLines, screenBytes, true)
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

// unframed is line without the sides of a box drawn around it.
func unframed(line string) string {
	return strings.TrimSpace(strings.Trim(line, "│┃║ "))
}

// plain joins lines with nothing in them but what prints, blank ones at either
// end and in a row dropped, cut to maxLines and maxBytes: the last bytes of
// them with fromEnd, else the first.
func plain(lines []string, maxLines, maxBytes int, fromEnd bool) string {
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
	out = out[:min(len(out), maxLines)]
	text := strings.TrimRight(strings.Join(out, "\n"), "\n")
	if len(text) > maxBytes {
		if fromEnd {
			text = text[len(text)-maxBytes:]
		} else {
			text = text[:maxBytes]
		}
		text = strings.ToValidUTF8(text, "")
	}
	return text
}
