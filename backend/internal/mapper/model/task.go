// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	"encoding/json"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func FromTaskModelToTaskEntity(m model.Task) entity.Task {
	var atts []entity.Attachment
	if len(m.Attachments) > 0 {
		_ = json.Unmarshal(m.Attachments, &atts)
	}

	msgs := make([]entity.Message, len(m.Messages))
	for i, msg := range m.Messages {
		msgs[i] = FromMessageModelToMessageEntity(msg)
	}

	return entity.Task{
		ID:                    m.ID,
		CreatedAt:             m.CreatedAt,
		UpdatedAt:             m.UpdatedAt,
		WorkspaceID:           m.WorkspaceID,
		UserID:                m.UserID,
		CreatedBy:             m.CreatedBy,
		Assignee:              m.Assignee,
		Status:                m.Status,
		Title:                 m.Title,
		Body:                  m.Body,
		Response:              m.Response,
		ReplyText:             m.ReplyText,
		Attachments:           atts,
		Messages:              msgs,
		ToolCalls:             FromToolCallModelsToToolCallEntities(m.ToolCalls),
		ToolCallCount:         m.ToolCallCount,
		CronSchedule:          m.CronSchedule,
		ParentID:              m.ParentID,
		SortOrder:             m.SortOrder,
		AllowAllCommands:      m.AllowAllCommands,
		ClearContext:          m.ClearContext,
		EventID:               m.EventID,
		WorkflowID:            m.WorkflowID,
		WorkflowDepth:         m.WorkflowDepth,
		CompletionTriggerType: m.CompletionTriggerType,
		CreatedByWorkspaceID:  m.CreatedByWorkspaceID,
		AgentNoteID:           m.AgentNoteID,
		ChosenAgentID:         m.AgentID,
		ChosenModelID:         m.AgentModelID,
		ChosenEffortID:        m.AgentEffortID,
	}
}

func FromMessageModelToMessageEntity(msg model.Message) entity.Message {
	var msgAtts []entity.Attachment
	if len(msg.Attachments) > 0 {
		_ = json.Unmarshal(msg.Attachments, &msgAtts)
	}
	var metadata any
	if len(msg.Metadata) > 0 {
		_ = json.Unmarshal(msg.Metadata, &metadata)
	}
	return entity.Message{
		ID:            msg.ID,
		CreatedAt:     msg.CreatedAt,
		TaskID:        msg.TaskID,
		UserID:        msg.UserID,
		Sender:        msg.Sender,
		Text:          msg.Text,
		Attachments:   msgAtts,
		Metadata:      metadata,
		AgentID:       msg.AgentID,
		AgentModelID:  msg.AgentModelID,
		AgentEffortID: msg.AgentEffortID,
	}
}

func FromToolCallModelsToToolCallEntities(tcs []model.ToolCall) []entity.ToolCall {
	res := make([]entity.ToolCall, len(tcs))
	for i, tc := range tcs {
		res[i] = entity.ToolCall{
			ID:           tc.ID,
			CreatedAt:    tc.CreatedAt,
			TaskID:       tc.TaskID,
			WorkspaceID:  tc.WorkspaceID,
			ToolName:     tc.ToolName,
			Description:  tc.Description,
			InputPreview: tc.InputPreview,
			Status:       tc.Status,
			Output:       tc.Output,
		}
	}
	return res
}
