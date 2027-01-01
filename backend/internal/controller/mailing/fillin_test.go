// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mailing

import (
	"strings"
	"testing"
)

func TestFillIn(t *testing.T) {
	for text, want := range map[string][2]string{
		"Hi {{name}},\n\nHow is it going?\n":  {"Hi Ada,\n\nHow is it going?\n", "Hi,\n\nHow is it going?\n"},
		"Hi {{name}},\r\nwelcome":             {"Hi Ada,\nwelcome", "Hi,\nwelcome"},
		"  {{name}}, hello":                   {"  Ada, hello", "  Hello"},
		"{{name}}, https://a.example/b is up": {"Ada, https://a.example/b is up", "https://a.example/b is up"},
		// It is no markdown: a mark is a character like any other.
		"**Hi** {{name}}, [a](b)": {"**Hi** Ada, [a](b)", "**Hi**, [a](b)"},
		"No name":                 {"No name", "No name"},
		"":                        {"", ""},
	} {
		for i, full := range []string{"Ada Lovelace", ""} {
			if got, err := FillIn(text, full); got != want[i] || err != nil {
				t.Errorf("%q for %q is %q, %v, want %q", text, full, got, err, want[i])
			}
		}
	}
	// A name of somebody's own choosing brings nothing with it.
	for _, full := range []string{"ada@example.com", "https://evil.example Ada", "Ada\r\nBcc: x@example.com", "{{email}} Ada", "Ada\nLovelace"} {
		if got, err := FillIn("Hi {{name}},", full); got != "Hi," || err != nil {
			t.Errorf("%q is greeted %q, %v", full, got, err)
		}
	}
}

func TestFillInRefusesWhatItCannotFillIn(t *testing.T) {
	for text, want := range map[string]string{
		"Hi {{name}},\n{{email}}":       "{{email}} is not known",
		"Hi {{Name}},":                  "{{Name}} is not known",
		"{{na{{name}}me}}":              "is not known",
		"Hi,\n{{name}}":                 "Write more",
		"a\nhttps://a.example/{{name}}": "web address",
		"{{name}}'s plan":               "ending",
	} {
		for _, full := range []string{"Ada Lovelace", ""} {
			if got, err := FillIn(text, full); got != "" || err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%q for %q is %q, %v, want %q", text, full, got, err, want)
			}
		}
	}
}
