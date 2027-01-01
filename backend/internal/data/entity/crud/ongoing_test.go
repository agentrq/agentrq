// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"errors"
	"strings"
	"testing"
)

func TestOngoingTaskErrorNamesAndSaysTheTask(t *testing.T) {
	for title, want := range map[string]string{
		"Fix the login":             "«Fix the login»",
		" Fix\n\tthe  login ":       "«Fix the login»",
		"":                          "An untitled task",
		" \n ":                      "An untitled task",
		strings.Repeat("é", 80):     "«" + strings.Repeat("é", 80) + "»",
		strings.Repeat("é", 81):     "«" + strings.Repeat("é", 79) + "…»",
		strings.Repeat("word ", 40): "«" + strings.Repeat("word ", 15) + "word…»",
	} {
		if got := (&OngoingTaskError{Title: title}).Name(); got != want {
			t.Errorf("Name() of %q = %q, want %q", title, got, want)
		}
	}
	one, three := &OngoingTaskError{}, &OngoingTaskError{More: 2}
	if !errors.Is(one, ErrAnotherTaskOngoing) {
		t.Error("it is no ErrAnotherTaskOngoing")
	}
	for got, want := range map[string]string{
		one.Sentence("«A»"):   "«A» is still ongoing in this workspace. Finish it first.",
		three.Sentence("«A»"): "«A» and 2 more are still ongoing in this workspace. Finish them first.",
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
