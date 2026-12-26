// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package stream

import (
	"regexp"
	"strings"
)

// ModelSwitchPrompt reports whether Claude Code's "Switch model?" question is
// on screen with its first choice, "Yes, switch to …", selected. Claude Code
// asks it after /model when the conversation is cached for the model it runs.
func (s *Screen) ModelSwitchPrompt() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	asked := false
	for _, line := range s.linesLocked() {
		line = strings.TrimSpace(line)
		switch {
		case !asked:
			asked = strings.HasPrefix(line, "Switch model?")
		case strings.HasPrefix(line, "❯") && strings.Contains(line, "Yes, switch to"):
			return true
		}
	}
	return false
}

// choiceSelected is one of Claude Code's numbered choices with its marker on it:
// "❯ 1. Yes", a question waiting for a person. A terminal UI may space it with
// a non-breaking space, which \s does not match.
var choiceSelected = regexp.MustCompile(`^❯[\s\x{00A0}]*\d+\.[\s\x{00A0}]`)

// confirming reports whether the last lines with any text, up to a blank one,
// are the "Enter to confirm" Claude Code ends a question with: a narrow
// terminal wraps it.
func confirming(lines []string) bool {
	last := ""
	for i := len(lines) - 1; i >= 0 && (lines[i] != "" || last == ""); i-- {
		last = lines[i]
	}
	return strings.HasPrefix(strings.ToLower(last), "enter to confirm")
}

// Asking reports whether Claude Code shows a question waiting for a person:
// one of its numbered choices selected, as a permission or a switch asks, or
// one without numbers, as "Trust this folder?", over an "Enter to confirm".
func (s *Screen) Asking() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	lines := s.linesLocked()
	marked := false
	for _, line := range lines {
		if choiceSelected.MatchString(line) {
			return true
		}
		marked = marked || strings.HasPrefix(line, "❯")
	}
	return marked && confirming(lines)
}
