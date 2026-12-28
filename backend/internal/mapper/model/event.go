// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func FromEventModelToEventEntity(m model.Event) entity.Event {
	return entity.Event{
		ID:                m.ID,
		CreatedAt:         m.CreatedAt,
		UpdatedAt:         m.UpdatedAt,
		UserID:            m.UserID,
		Name:              m.Name,
		PayloadGuidelines: m.PayloadGuidelines,
	}
}

func FromEventTriggerModelToEventTriggerEntity(m model.EventTrigger) entity.EventTrigger {
	return entity.EventTrigger{
		ID:               m.ID,
		CreatedAt:        m.CreatedAt,
		UpdatedAt:        m.UpdatedAt,
		EventID:          m.EventID,
		WorkspaceID:      m.WorkspaceID,
		UserID:           m.UserID,
		Title:            m.Title,
		Body:             m.Body,
		Assignee:         m.Assignee,
		CronSchedule:     m.CronSchedule,
		AllowAllCommands: m.AllowAllCommands,
		EmitEventID:      m.EmitEventID,
		TargetKind:       m.TargetKind,
		TargetID:         m.TargetID,
		Status:           m.Status,
	}
}
