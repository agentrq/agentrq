// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"testing"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// A message waits only for an agent already on the task: one not started is
// offered whole, and the person's own task has no agent.
func TestWaitsForAgent(t *testing.T) {
	for status, want := range map[string]bool{"ongoing": true, "blocked": true, "completed": true, "rejected": true, "notstarted": false, "cron": false} {
		if got := waitsForAgent(model.Task{Assignee: "agent", Status: status}); got != want {
			t.Errorf("%s: %v, want %v", status, got, want)
		}
		if waitsForAgent(model.Task{Assignee: "human", Status: status}) {
			t.Errorf("%s: waits though the task is the person's", status)
		}
	}
}
