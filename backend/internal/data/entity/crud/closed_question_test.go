// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"errors"
	"testing"
)

func TestCheckClosedQuestion(t *testing.T) {
	question := func(status, closed string) map[string]any {
		return map[string]any{"type": "elicitation_request", "status": status, "taskClosed": closed}
	}
	for name, tc := range map[string]struct {
		card, update map[string]any
		refused      bool
	}{
		"an answer after the close": {question("cancel", "rejected"), map[string]any{"status": "accept"}, true},
		"closed again":              {question("cancel", "rejected"), map[string]any{"status": "cancel"}, false},
		"the agent had it before":   {question("cancel", "rejected"), map[string]any{"status": "accept", "taskClosed": nil}, false},
		"another key":               {question("cancel", "rejected"), map[string]any{"heldForAgent": nil}, false},
		"an open question":          {question("pending", ""), map[string]any{"status": "accept"}, false},
		"a permission request":      {map[string]any{"type": "permission_request", "status": "deny", "taskClosed": "rejected"}, map[string]any{"status": "allow"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			var closed *TaskClosedError
			if err := CheckClosedQuestion(tc.card, tc.update); errors.As(err, &closed) != tc.refused || tc.refused && closed.Status != "rejected" {
				t.Errorf("refused with %v", err)
			}
		})
	}
}
