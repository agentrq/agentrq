// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package security

import "testing"

func TestUsableRootToken(t *testing.T) {
	for token, want := range map[string]bool{
		"":                     false,
		" \t\n":                false,
		"agentrq":              false,
		" agentrq\n":           false,
		"AgentRQ":              false,
		"agentrq-qa":           false,
		"agentrq-verify":       false,
		"qa-root-token":        false,
		"CHANGE-ME":            false,
		"change-me":            false,
		"CHANGE-ME-ROOT-TOKEN": false,
		"...":                  false,
		"<a long random string: it opens the admin pages>": false,
		"agentrq-of-my-own":     true,
		" 6f1c0e7a5b2d49e88a31": true,
		"s3cret":                true,
	} {
		if got := UsableRootToken(token); got != want {
			t.Errorf("UsableRootToken(%q) = %v, want %v", token, got, want)
		}
	}
}
