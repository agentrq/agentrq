// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func TestFromWorkflowModelToWorkflowEntity(t *testing.T) {
	got := FromWorkflowModelToWorkflowEntity(model.Workflow{
		ID: 5, CreatedAt: at, UpdatedAt: at, UserID: 9, Name: "release",
		Description: "d", StartEventID: 10, Layout: []byte(`{"x":1}`),
	})
	want := entity.Workflow{
		ID: 5, CreatedAt: at, UpdatedAt: at, UserID: 9, Name: "release",
		Description: "d", StartEventID: 10, Layout: `{"x":1}`,
	}
	if got != want {
		t.Errorf("the workflow came out as %+v, want %+v", got, want)
	}
}

func TestFromWorkflowStepModelToWorkflowStepEntity(t *testing.T) {
	got := FromWorkflowStepModelToWorkflowStepEntity(model.WorkflowStep{
		ID: 300, CreatedAt: at, UpdatedAt: at, WorkflowID: 5, UserID: 9, EventID: 10,
		WorkspaceID: 20, EmitEventID: 11, Title: "t", Body: "b", Assignee: "agent", AllowAllCommands: true,
	})
	want := entity.WorkflowStep{
		ID: 300, CreatedAt: at, UpdatedAt: at, WorkflowID: 5, UserID: 9, EventID: 10,
		WorkspaceID: 20, EmitEventID: 11, Title: "t", Body: "b", Assignee: "agent", AllowAllCommands: true,
	}
	if got != want {
		t.Errorf("the step came out as %+v, want %+v", got, want)
	}
}
