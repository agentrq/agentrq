// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"errors"
	"testing"
)

func TestCheckClosedCard(t *testing.T) {
	question := func(status, closed string) map[string]any {
		return map[string]any{"type": "elicitation_request", "status": status, "taskClosed": closed}
	}
	request := map[string]any{"type": "permission_request", "status": "deny", "taskClosed": "rejected"}
	for name, tc := range map[string]struct {
		card, update map[string]any
		refused      bool
	}{
		"an answer after the close": {question("cancel", "rejected"), map[string]any{"status": "accept"}, true},
		"closed again":              {question("cancel", "rejected"), map[string]any{"status": "cancel"}, false},
		"the agent had it before":   {question("cancel", "rejected"), map[string]any{"status": "accept", "taskClosed": nil}, false},
		"closed, answered since":    {question("accept", "rejected"), map[string]any{"status": "cancel"}, false},
		"another key":               {question("cancel", "rejected"), map[string]any{"heldForAgent": nil}, false},
		"an open question":          {question("pending", ""), map[string]any{"status": "accept"}, false},
		"an allow after the close":  {request, map[string]any{"status": "allow", "heldForAgent": true}, true},
		"an allow always after it":  {request, map[string]any{"status": "allow_always"}, true},
		"waiting again after it":    {request, map[string]any{"status": "pending"}, true},
		"a no after the close":      {request, map[string]any{"status": "cancelled"}, false},
		"an allow it had before":    {request, map[string]any{"status": "allow", "taskClosed": nil}, false},
	} {
		t.Run(name, func(t *testing.T) {
			var closed *TaskClosedError
			if err := CheckClosedCard(tc.card, tc.update); errors.As(err, &closed) != tc.refused || tc.refused && closed.Status != "rejected" {
				t.Errorf("refused with %v", err)
			}
		})
	}
}
