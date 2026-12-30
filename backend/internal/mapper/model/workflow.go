// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func FromWorkflowModelToWorkflowEntity(m model.Workflow) entity.Workflow {
	return entity.Workflow{
		ID:           m.ID,
		CreatedAt:    m.CreatedAt,
		UpdatedAt:    m.UpdatedAt,
		UserID:       m.UserID,
		Name:         m.Name,
		Description:  m.Description,
		StartEventID: m.StartEventID,
		Layout:       string(m.Layout),
	}
}

func FromWorkflowStepModelToWorkflowStepEntity(m model.WorkflowStep) entity.WorkflowStep {
	return entity.WorkflowStep{
		ID:               m.ID,
		CreatedAt:        m.CreatedAt,
		UpdatedAt:        m.UpdatedAt,
		WorkflowID:       m.WorkflowID,
		UserID:           m.UserID,
		EventID:          m.EventID,
		WorkspaceID:      m.WorkspaceID,
		EmitEventID:      m.EmitEventID,
		Title:            m.Title,
		Body:             m.Body,
		Assignee:         m.Assignee,
		AllowAllCommands: m.AllowAllCommands,
		Status:           m.Status,
	}
}
