// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package stream

import (
	"os"
	"strings"
	"testing"
)

// modelSwitchPrompt is Claude Code's question after /model on a cached
// conversation, as a person saw it, with the choice selected.
func modelSwitchPrompt(selected string) []byte {
	yes, no := "  1. Yes, switch to Haiku 5.5", "  2. No, go back"
	if selected == "yes" {
		yes = "❯ 1. Yes, switch to Haiku 5.5"
	} else if selected == "no" {
		no = "❯ 2. No, go back"
	}
	return []byte(strings.Join([]string{
		"  Switch model?",
		"  Your next response will be slower and use more tokens",
		"",
		"  This conversation is cached for the current model. Switching to Haiku 5.5 means the full history gets re-read.",
		"",
		"  " + yes,
		"  " + no,
		"",
		"  Enter to confirm · Esc to cancel",
	}, "\r\n"))
}

func TestModelSwitchPrompt(t *testing.T) {
	for _, tc := range []struct {
		name string
		out  []byte
		want bool
	}{
		{"nothing printed", nil, false},
		{"the question, with Yes selected", modelSwitchPrompt("yes"), true},
		{"the question, with No selected", modelSwitchPrompt("no"), false},
		{"a choice to switch with no question above it", []byte("❯ 1. Yes, switch to Haiku 5.5"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewScreen(120, 30)
			if _, err := s.Write(tc.out); err != nil {
				t.Fatal(err)
			}
			if got := s.ModelSwitchPrompt(); got != tc.want {
				t.Errorf("ModelSwitchPrompt() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestAsking(t *testing.T) {
	for _, tc := range []struct {
		name string
		out  []byte
		want bool
	}{
		{"nothing printed", nil, false},
		{"a question with a choice selected", modelSwitchPrompt("no"), true},
		{"a permission question", []byte("Do you want to proceed?\r\n ❯ 1. Yes\r\n   2. No"), true},
		{"a choice spaced with non-breaking spaces", []byte("Do you want to proceed?\r\n ❯\u00a01.\u00a0Yes\r\n   2. No"), true},
		{"the choices with none selected", modelSwitchPrompt(""), false},
		{"a question whose choices have no numbers",
			[]byte("Trust this folder?\r\n\r\n❯ No, exit\r\n  Yes, I trust this folder\r\n\r\nenter to confirm · esc to cancel\r\n"), true},
		{"one wrapped by a narrow terminal",
			[]byte("Trust this folder?\r\n\r\n❯ No, exit\r\n  Yes, I trust this folder\r\n\r\nenter to confirm · esc to\r\ncancel\r\n"), true},
		{"a question answered since", []byte("enter to confirm · esc to cancel\r\n\r\n❯ "), false},
		{"a marker on something that is not a choice", []byte("❯ fix the failing test"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewScreen(120, 30)
			if _, err := s.Write(tc.out); err != nil {
				t.Fatal(err)
			}
			if got := s.Asking(); got != tc.want {
				t.Errorf("Asking() = %v, want %v", got, tc.want)
			}
		})
	}
}

// A question Claude Code asks of its own, with its AskUserQuestion tool, as
// Claude Code 2.1.337 printed it on a 120×40 terminal, recorded: the screen a
// session sat on for hours in #1669. Its first choice is selected, as when it
// comes up.
func TestAskingSeesClaudeCodesOwnQuestion(t *testing.T) {
	recorded, err := os.ReadFile("testdata/askuserquestion.bin")
	if err != nil {
		t.Fatal(err)
	}
	s := NewScreen(120, 40)
	if _, err := s.Write(recorded); err != nil {
		t.Fatal(err)
	}
	if !s.Asking() {
		t.Errorf("Asking() = false for Claude Code's own question with \"❯ 1. Yellow\" selected, want true")
	}
}
