// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	"encoding/json"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/storedlink"
)

// storedLinks moves each attachment's saved link to where it reads now.
func storedLinks(atts []entity.Attachment) {
	for i := range atts {
		atts[i].URL = storedlink.Read(atts[i].URL)
	}
}

func FromTaskModelToTaskEntity(m model.Task) entity.Task {
	var atts []entity.Attachment
	if len(m.Attachments) > 0 {
		_ = json.Unmarshal(m.Attachments, &atts)
		storedLinks(atts)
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
		CronDueAt:             m.CronDueAt,
		ParentID:              m.ParentID,
		SortOrder:             m.SortOrder,
		AllowAllCommands:      m.AllowAllCommands,
		GivenBackAt:           m.GivenBackAt,
		ClearContext:          m.ClearContext,
		TriggerID:             m.TriggerID,
		EventID:               m.EventID,
		WorkflowID:            m.WorkflowID,
		WorkflowDepth:         m.WorkflowDepth,
		CompletionTriggerType: m.CompletionTriggerType,
		CreatedByWorkspaceID:  m.CreatedByWorkspaceID,
		CreatedByUserID:       m.CreatedByUserID,
		MadeForUserID:         m.MadeForUserID,
		ChangedForUserID:      m.ChangedForUserID,
		AgentNoteID:           m.AgentNoteID,
		ChosenAgentID:         m.AgentID,
		ChosenModelID:         m.AgentModelID,
		ChosenEffortID:        m.AgentEffortID,
		ChosenModeID:          m.AgentModeID,
	}
}

func FromTaskModelsToTaskEntities(ms []model.Task) []entity.Task {
	res := make([]entity.Task, len(ms))
	for i, m := range ms {
		res[i] = FromTaskModelToTaskEntity(m)
	}
	return res
}

// FromTaskEntityToTaskModel is the task's row. Its messages and tool calls
// are rows of their own, written apart from it, and its attachments are
// encoded only when it has some, so a task without leaves the column empty.
func FromTaskEntityToTaskModel(e entity.Task) model.Task {
	m := model.Task{
		ID:                    e.ID,
		CreatedAt:             e.CreatedAt,
		UpdatedAt:             e.UpdatedAt,
		WorkspaceID:           e.WorkspaceID,
		UserID:                e.UserID,
		CreatedBy:             e.CreatedBy,
		Assignee:              e.Assignee,
		Status:                e.Status,
		Title:                 e.Title,
		Body:                  e.Body,
		Response:              e.Response,
		ReplyText:             e.ReplyText,
		CronSchedule:          e.CronSchedule,
		CronDueAt:             e.CronDueAt,
		ParentID:              e.ParentID,
		SortOrder:             e.SortOrder,
		AllowAllCommands:      e.AllowAllCommands,
		GivenBackAt:           e.GivenBackAt,
		ClearContext:          e.ClearContext,
		TriggerID:             e.TriggerID,
		EventID:               e.EventID,
		WorkflowID:            e.WorkflowID,
		WorkflowDepth:         e.WorkflowDepth,
		CompletionTriggerType: e.CompletionTriggerType,
		CreatedByWorkspaceID:  e.CreatedByWorkspaceID,
		CreatedByUserID:       e.CreatedByUserID,
		MadeForUserID:         e.MadeForUserID,
		ChangedForUserID:      e.ChangedForUserID,
		AgentNoteID:           e.AgentNoteID,
		AgentID:               e.ChosenAgentID,
		AgentModelID:          e.ChosenModelID,
		AgentEffortID:         e.ChosenEffortID,
		AgentModeID:           e.ChosenModeID,
		BlockerTaskIDs:        e.BlockerTaskIDs,
	}
	if len(e.Attachments) > 0 {
		// An attachment is strings alone, which always encode.
		m.Attachments, _ = json.Marshal(e.Attachments)
	}
	return m
}

// FromTaskModelsToTaskBlockerEntities maps the tasks at the other end of a
// task's links.
func FromTaskModelsToTaskBlockerEntities(ms []model.Task) []entity.TaskBlocker {
	es := make([]entity.TaskBlocker, len(ms))
	for i, m := range ms {
		es[i] = entity.TaskBlocker{TaskID: m.ID, WorkspaceID: m.WorkspaceID, Title: m.Title, Status: m.Status}
	}
	return es
}

func FromMessageModelToMessageEntity(msg model.Message) entity.Message {
	var msgAtts []entity.Attachment
	if len(msg.Attachments) > 0 {
		_ = json.Unmarshal(msg.Attachments, &msgAtts)
		storedLinks(msgAtts)
	}
	var metadata any
	raw := storedlink.ReadIn(msg.Metadata)
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &metadata)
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
		MetadataJSON:  raw,
		AgentID:       msg.AgentID,
		AgentModelID:  msg.AgentModelID,
		AgentEffortID: msg.AgentEffortID,
		ByUserID:      msg.ByUserID,
		ClientKey:     msg.ClientKey,
		WaitsForAgent: msg.WaitsForAgent,
		NotDelivered:  msg.NotDelivered,
	}
}

func FromToolCallModelsToToolCallEntities(tcs []model.ToolCall) []entity.ToolCall {
	res := make([]entity.ToolCall, len(tcs))
	for i, tc := range tcs {
		res[i] = FromToolCallModelToToolCallEntity(tc)
	}
	return res
}

func FromToolCallModelToToolCallEntity(tc model.ToolCall) entity.ToolCall {
	return entity.ToolCall{
		ID:           tc.ID,
		CreatedAt:    tc.CreatedAt,
		TaskID:       tc.TaskID,
		WorkspaceID:  tc.WorkspaceID,
		ToolName:     tc.ToolName,
		Description:  tc.Description,
		InputPreview: tc.InputPreview,
		Status:       tc.Status,
		Output:       tc.Output,
		CallID:       tc.CallID,
	}
}

func FromToolCallEntityToToolCallModel(tc entity.ToolCall) model.ToolCall {
	return model.ToolCall{
		ID:           tc.ID,
		CreatedAt:    tc.CreatedAt,
		TaskID:       tc.TaskID,
		WorkspaceID:  tc.WorkspaceID,
		ToolName:     tc.ToolName,
		Description:  tc.Description,
		InputPreview: tc.InputPreview,
		Status:       tc.Status,
		Output:       tc.Output,
		CallID:       tc.CallID,
	}
}

// FromTaskPlanModelToTaskPlanEntity is a stored plan, or nil for none.
func FromTaskPlanModelToTaskPlanEntity(p *model.TaskPlan) *entity.TaskPlan {
	if p == nil {
		return nil
	}
	return &entity.TaskPlan{ID: p.ID, Content: p.Content, Version: p.Version, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt}
}
