// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package stream

import (
	"strings"
	"testing"
)

func screenOf(t *testing.T, lines ...string) *Screen {
	t.Helper()
	s := NewScreen(80, 100)
	if _, err := s.Write([]byte(strings.Join(lines, "\r\n"))); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestQuestionIsTheDialogAndNothingAboveIt(t *testing.T) {
	s := screenOf(t,
		"earlier output",
		"\x1b[31m────────────────────\x1b[0m",
		" \x1b[1mBash command\x1b[0m",
		"",
		"",
		"   rm -rf build",
		"",
		" Do you want to proceed?",
		" ❯ 1. Yes",
		"   2. No",
		"",
		" Esc to cancel",
	)
	// Lines are read without the blanks before them.
	want := "Bash command\n\nrm -rf build\n\nDo you want to proceed?\n❯ 1. Yes\n2. No\n\nEsc to cancel"
	if got := s.Question(); got != want {
		t.Errorf("Question() = %q, want %q", got, want)
	}
}

func TestQuestionWithoutNumbers(t *testing.T) {
	s := screenOf(t, "──────────", " Trust this folder?", "", " ❯ Yes, proceed", "   No", "", " Enter to confirm")
	if got, want := s.Question(), "Trust this folder?\n\n❯ Yes, proceed\nNo\n\nEnter to confirm"; got != want {
		t.Errorf("Question() = %q, want %q", got, want)
	}
}

func TestNoQuestionNoText(t *testing.T) {
	if got := screenOf(t, "❯ type here", "thinking").Question(); got != "" {
		t.Errorf("Question() = %q, want none", got)
	}
}

func TestTextIsTheLastLinesCut(t *testing.T) {
	var lines []string
	for range 70 {
		lines = append(lines, "x")
	}
	lines = append(lines, "the end", "", "")
	got := screenOf(t, lines...).Text()
	if !strings.HasSuffix(got, "the end") || strings.Count(got, "\n") != screenLines-1 {
		t.Errorf("Text() = %d lines, ends %q", strings.Count(got, "\n")+1, got[max(0, len(got)-20):])
	}
	if got := plain([]string{"above", strings.Repeat("─", 8), "below"}, 5, 100, true); got != "above\nbelow" {
		t.Errorf("a rule was taken: %q", got)
	}
	if got := plain([]string{strings.Repeat("é", 100)}, 5, 11, false); got != "ééééé" {
		t.Errorf("cut = %q", got)
	}
	if got := plain([]string{"first line", "last"}, 5, 6, true); got != "e\nlast" {
		t.Errorf("cut from the end = %q", got)
	}
	if got := plain([]string{"a\x07b\tc"}, 5, 100, false); got != "ab c" {
		t.Errorf("control characters = %q", got)
	}
}
