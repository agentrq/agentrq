// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	"reflect"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"gorm.io/datatypes"
)

var at = time.Date(2026, 12, 5, 9, 30, 0, 0, time.UTC)

func TestFromTaskModelToTaskEntity(t *testing.T) {
	t.Run("every column reaches the entity, with the task's messages and tool calls", func(t *testing.T) {
		got := FromTaskModelToTaskEntity(model.Task{
			ID: 1, CreatedAt: at, UpdatedAt: at.Add(time.Minute), UserID: 3, WorkspaceID: 2,
			CreatedBy: "human", Assignee: "agent", Status: "ongoing", Title: "Ship it", Body: "the body",
			Response: "done", ReplyText: "a reply",
			Attachments:   datatypes.JSON(`[{"id":"a1","filename":"notes.txt","mimeType":"text/plain"}]`),
			Messages:      []model.Message{{ID: 10, TaskID: 1, Sender: "agent", Text: "on it"}},
			ToolCalls:     []model.ToolCall{{ID: 20, TaskID: 1, ToolName: "Bash", Status: "allowed"}},
			ToolCallCount: 1, CronSchedule: "0 * * * *", ParentID: 4, SortOrder: 1.5,
			AllowAllCommands: true, ClearContext: true, EventID: 5, WorkflowID: 6, WorkflowDepth: 2,
			CompletionTriggerType: 1, CreatedByWorkspaceID: 7, AgentNoteID: 8,
			AgentID: 9, AgentModelID: 11, AgentEffortID: 12,
		})
		want := entity.Task{
			ID: 1, CreatedAt: at, UpdatedAt: at.Add(time.Minute), UserID: 3, WorkspaceID: 2,
			CreatedBy: "human", Assignee: "agent", Status: "ongoing", Title: "Ship it", Body: "the body",
			Response: "done", ReplyText: "a reply",
			Attachments:   []entity.Attachment{{ID: "a1", Filename: "notes.txt", MimeType: "text/plain"}},
			Messages:      []entity.Message{{ID: 10, TaskID: 1, Sender: "agent", Text: "on it"}},
			ToolCalls:     []entity.ToolCall{{ID: 20, TaskID: 1, ToolName: "Bash", Status: "allowed"}},
			ToolCallCount: 1, CronSchedule: "0 * * * *", ParentID: 4, SortOrder: 1.5,
			AllowAllCommands: true, ClearContext: true, EventID: 5, WorkflowID: 6, WorkflowDepth: 2,
			CompletionTriggerType: 1, CreatedByWorkspaceID: 7, AgentNoteID: 8,
			ChosenAgentID: 9, ChosenModelID: 11, ChosenEffortID: 12,
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("the task came out as\n%+v\nwant\n%+v", got, want)
		}
	})

	t.Run("a task with nothing attached has no attachments and empty lists", func(t *testing.T) {
		got := FromTaskModelToTaskEntity(model.Task{ID: 1})
		if got.Attachments != nil {
			t.Errorf("attachments are %+v, want none", got.Attachments)
		}
		if got.Messages == nil || len(got.Messages) != 0 {
			t.Errorf("messages are %#v, want an empty list", got.Messages)
		}
		if got.ToolCalls == nil || len(got.ToolCalls) != 0 {
			t.Errorf("tool calls are %#v, want an empty list", got.ToolCalls)
		}
	})

	t.Run("attachments that are not JSON are left out", func(t *testing.T) {
		got := FromTaskModelToTaskEntity(model.Task{Attachments: datatypes.JSON(`not json`)})
		if got.Attachments != nil {
			t.Errorf("attachments are %+v, want none", got.Attachments)
		}
	})
}

func TestFromMessageModelToMessageEntity(t *testing.T) {
	t.Run("every column reaches the entity, attachments and metadata decoded", func(t *testing.T) {
		got := FromMessageModelToMessageEntity(model.Message{
			ID: 10, CreatedAt: at, TaskID: 1, UserID: 3, Sender: "agent", Text: "see the file",
			Attachments: datatypes.JSON(`[{"id":"a2","filename":"chart.png"}]`),
			Metadata:    datatypes.JSON(`{"type":"permission_request"}`),
			AgentID:     9, AgentModelID: 11, AgentEffortID: 12,
		})
		want := entity.Message{
			ID: 10, CreatedAt: at, TaskID: 1, UserID: 3, Sender: "agent", Text: "see the file",
			Attachments: []entity.Attachment{{ID: "a2", Filename: "chart.png"}},
			Metadata:    map[string]any{"type": "permission_request"},
			AgentID:     9, AgentModelID: 11, AgentEffortID: 12,
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("the message came out as\n%+v\nwant\n%+v", got, want)
		}
	})

	t.Run("a message with no attachments or metadata has neither", func(t *testing.T) {
		got := FromMessageModelToMessageEntity(model.Message{ID: 10, Text: "plain"})
		if got.Attachments != nil || got.Metadata != nil {
			t.Errorf("attachments %+v and metadata %+v, want neither", got.Attachments, got.Metadata)
		}
	})

	t.Run("attachments and metadata that are not JSON are left out", func(t *testing.T) {
		got := FromMessageModelToMessageEntity(model.Message{
			Attachments: datatypes.JSON(`[`),
			Metadata:    datatypes.JSON(`{`),
		})
		if got.Attachments != nil || got.Metadata != nil {
			t.Errorf("attachments %+v and metadata %+v, want neither", got.Attachments, got.Metadata)
		}
	})
}

func TestFromToolCallModelsToToolCallEntities(t *testing.T) {
	t.Run("every column of every call reaches the entities, in order", func(t *testing.T) {
		got := FromToolCallModelsToToolCallEntities([]model.ToolCall{
			{ID: 20, CreatedAt: at, TaskID: 1, WorkspaceID: 2, ToolName: "Bash", Description: "list files",
				InputPreview: "ls", Status: "failed", Output: "permission denied"},
			{ID: 21, TaskID: 1, ToolName: "Edit", Status: "pending"},
		})
		want := []entity.ToolCall{
			{ID: 20, CreatedAt: at, TaskID: 1, WorkspaceID: 2, ToolName: "Bash", Description: "list files",
				InputPreview: "ls", Status: "failed", Output: "permission denied"},
			{ID: 21, TaskID: 1, ToolName: "Edit", Status: "pending"},
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("the tool calls came out as\n%+v\nwant\n%+v", got, want)
		}
	})

	t.Run("no calls is an empty list, not nil", func(t *testing.T) {
		if got := FromToolCallModelsToToolCallEntities(nil); got == nil || len(got) != 0 {
			t.Errorf("no tool calls came out as %#v, want an empty list", got)
		}
	})
}
