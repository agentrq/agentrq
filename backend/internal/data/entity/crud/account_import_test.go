// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import "testing"

func TestAccountImportRefusedNamesTheFirstProblem(t *testing.T) {
	if got := (&AccountImportRefused{Problems: []string{"a"}}).Error(); got != "This file cannot be imported: a" {
		t.Errorf("one problem: %q", got)
	}
	if got := (&AccountImportRefused{Problems: []string{"a", "b", "c"}}).Error(); got != "This file cannot be imported: a (and 2 more)" {
		t.Errorf("three problems: %q", got)
	}
	if got := (&AccountImportRefused{Problems: []string{"a", "b", "and 7 more problems"}, Dropped: 7}).Error(); got != "This file cannot be imported: a (and 8 more)" {
		t.Errorf("problems past the cap: %q", got)
	}
}

func TestAccountImportErrorIsItsMessage(t *testing.T) {
	if got := (&AccountImportError{Status: 409, Message: "busy"}).Error(); got != "busy" {
		t.Errorf("said %q", got)
	}
}
