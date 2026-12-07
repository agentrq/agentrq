// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package telemetry

import (
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// An issue an event's trigger created is counted apart from one a member
// created.
func TestIssueTriggeredIsCountedApart(t *testing.T) {
	if id, ok := crudActionID(entity.ActionIssueTriggered); !ok || id != model.ActionIDIssueTriggered || id == model.ActionIDIssueCreate {
		t.Errorf("issue_triggered maps to %d, %v", id, ok)
	}
	if got := entity.ActionIssueTriggered.String(); got != "issue_triggered" {
		t.Errorf("named %q", got)
	}
}
