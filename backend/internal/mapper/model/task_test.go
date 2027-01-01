// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/storedlink"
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

func TestFromTaskModelsToTaskEntities(t *testing.T) {
	got := FromTaskModelsToTaskEntities([]model.Task{{ID: 1, Title: "One", AgentID: 9}, {ID: 2, Title: "Two"}})
	want := []entity.Task{
		FromTaskModelToTaskEntity(model.Task{ID: 1, Title: "One", AgentID: 9}),
		FromTaskModelToTaskEntity(model.Task{ID: 2, Title: "Two"}),
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the tasks came out as\n%+v\nwant\n%+v", got, want)
	}
	if got := FromTaskModelsToTaskEntities(nil); got == nil || len(got) != 0 {
		t.Errorf("no tasks came out as %#v, want an empty list", got)
	}
}

func TestFromTaskEntityToTaskModel(t *testing.T) {
	t.Run("every column of the row reaches the model, attachments encoded", func(t *testing.T) {
		got := FromTaskEntityToTaskModel(entity.Task{
			ID: 1, CreatedAt: at, UpdatedAt: at.Add(time.Minute), UserID: 3, WorkspaceID: 2,
			CreatedBy: "agent", Assignee: "agent", Status: "notstarted", Title: "Ship it", Body: "the body",
			Response: "done", ReplyText: "a reply",
			Attachments:  []entity.Attachment{{ID: "a1", Filename: "notes.txt", MimeType: "text/plain", URL: "https://x/a1"}},
			CronSchedule: "0 * * * *", ParentID: 4, SortOrder: 1.5,
			AllowAllCommands: true, ClearContext: true, EventID: 5, WorkflowID: 6, WorkflowDepth: 2,
			CompletionTriggerType: 1, CreatedByWorkspaceID: 7, AgentNoteID: 8,
			ChosenAgentID: 9, ChosenModelID: 11, ChosenEffortID: 12,
		})
		want := model.Task{
			ID: 1, CreatedAt: at, UpdatedAt: at.Add(time.Minute), UserID: 3, WorkspaceID: 2,
			CreatedBy: "agent", Assignee: "agent", Status: "notstarted", Title: "Ship it", Body: "the body",
			Response: "done", ReplyText: "a reply",
			Attachments:  datatypes.JSON(`[{"id":"a1","filename":"notes.txt","mimeType":"text/plain","data":"","url":"https://x/a1"}]`),
			CronSchedule: "0 * * * *", ParentID: 4, SortOrder: 1.5,
			AllowAllCommands: true, ClearContext: true, EventID: 5, WorkflowID: 6, WorkflowDepth: 2,
			CompletionTriggerType: 1, CreatedByWorkspaceID: 7, AgentNoteID: 8,
			AgentID: 9, AgentModelID: 11, AgentEffortID: 12,
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("the task came out as\n%+v\nwant\n%+v", got, want)
		}
	})

	t.Run("the row alone: no attachments leaves the column empty, and messages and tool calls stay out", func(t *testing.T) {
		got := FromTaskEntityToTaskModel(entity.Task{
			ID:        1,
			Messages:  []entity.Message{{ID: 10, Text: "on it"}},
			ToolCalls: []entity.ToolCall{{ID: 20, ToolName: "Bash"}},
		})
		if got.Attachments != nil || got.Messages != nil || got.ToolCalls != nil {
			t.Errorf("attachments %q, messages %+v and tool calls %+v, want none", got.Attachments, got.Messages, got.ToolCalls)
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
			Attachments:  []entity.Attachment{{ID: "a2", Filename: "chart.png"}},
			Metadata:     map[string]any{"type": "permission_request"},
			MetadataJSON: []byte(`{"type":"permission_request"}`),
			AgentID:      9, AgentModelID: 11, AgentEffortID: 12,
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("the message came out as\n%+v\nwant\n%+v", got, want)
		}
	})

	t.Run("a message with no attachments or metadata has neither", func(t *testing.T) {
		got := FromMessageModelToMessageEntity(model.Message{ID: 10, Text: "plain"})
		if got.Attachments != nil || got.Metadata != nil || got.MetadataJSON != nil {
			t.Errorf("attachments %+v, metadata %+v and stored metadata %q, want none", got.Attachments, got.Metadata, got.MetadataJSON)
		}
	})

	t.Run("attachments and metadata that are not JSON are left out, but the metadata as stored stays", func(t *testing.T) {
		got := FromMessageModelToMessageEntity(model.Message{
			Attachments: datatypes.JSON(`[`),
			Metadata:    datatypes.JSON(`{`),
		})
		if got.Attachments != nil || got.Metadata != nil || string(got.MetadataJSON) != `{` {
			t.Errorf("attachments %+v, metadata %+v and stored metadata %q, want neither and {", got.Attachments, got.Metadata, got.MetadataJSON)
		}
	})

	t.Run("the metadata as stored keeps its key order and spacing", func(t *testing.T) {
		stored := `{"z": 1, "a": {"y": 2, "b": 3}}`
		got := FromMessageModelToMessageEntity(model.Message{Metadata: datatypes.JSON(stored)})
		if string(got.MetadataJSON) != stored {
			t.Errorf("the metadata as stored came out as %q, want %q", got.MetadataJSON, stored)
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

func TestFromToolCallEntityToToolCallModel(t *testing.T) {
	e := entity.ToolCall{ID: 20, CreatedAt: at, TaskID: 1, WorkspaceID: 2, ToolName: "Bash", Description: "list files",
		InputPreview: "ls", Status: "failed", Output: "permission denied"}
	want := model.ToolCall{ID: 20, CreatedAt: at, TaskID: 1, WorkspaceID: 2, ToolName: "Bash", Description: "list files",
		InputPreview: "ls", Status: "failed", Output: "permission denied"}
	got := FromToolCallEntityToToolCallModel(e)
	if got != want {
		t.Errorf("the row came out as\n%+v\nwant\n%+v", got, want)
	}
	if back := FromToolCallModelToToolCallEntity(got); back != e {
		t.Errorf("mapped back as\n%+v\nwant\n%+v", back, e)
	}
}

// A stored plan reads back field for field; no plan is none.
func TestFromTaskPlanModelToTaskPlanEntity(t *testing.T) {
	at := time.Date(2026, 12, 5, 6, 0, 0, 0, time.UTC)
	got := FromTaskPlanModelToTaskPlanEntity(&model.TaskPlan{ID: 44, Content: "- [ ] Read", Version: 3, CreatedAt: at, UpdatedAt: at.Add(time.Minute)})
	want := &entity.TaskPlan{ID: 44, Content: "- [ ] Read", Version: 3, CreatedAt: at, UpdatedAt: at.Add(time.Minute)}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("plan = %+v, want %+v", got, want)
	}
	if FromTaskPlanModelToTaskPlanEntity(nil) != nil {
		t.Error("no plan came back as one")
	}
}

// A link saved at a bucket that is private now reads at the server, on the
// task and on its messages.
func TestFromTaskModelToTaskEntityMovesBucketLinks(t *testing.T) {
	storedlink.SetMoves(storedlink.Move{From: "https://s3/b", To: "https://app/storage"})
	defer storedlink.SetMoves()
	att := datatypes.JSON(`[{"id":"a","url":"https://s3/b/artifacts/k"},{"id":"c","url":"https://elsewhere/c"}]`)
	card := datatypes.JSON(`{"type":"a2ui","media":{"url":"https://s3/b/artifacts/k"}}`)
	got := FromTaskModelToTaskEntity(model.Task{Attachments: att, Messages: []model.Message{{Attachments: att, Metadata: card}}})
	// So is a card's media, as the app and an agent read it.
	if want := `{"type":"a2ui","media":{"url":"https://app/storage/artifacts/k"}}`; string(got.Messages[0].MetadataJSON) != want {
		t.Errorf("card = %s", got.Messages[0].MetadataJSON)
	}
	if m, _ := got.Messages[0].Metadata.(map[string]any); m["media"].(map[string]any)["url"] != "https://app/storage/artifacts/k" {
		t.Errorf("metadata = %v", got.Messages[0].Metadata)
	}
	for _, atts := range [][]entity.Attachment{got.Attachments, got.Messages[0].Attachments} {
		if len(atts) != 2 || atts[0].URL != "https://app/storage/artifacts/k" || atts[1].URL != "https://elsewhere/c" {
			t.Errorf("attachments = %+v", atts)
		}
	}
}

// A task must come back from its entity as the row it was: a field the two
// mappers leave out is lost when a controller hands a task on.
func TestTaskRoundTripKeepsTheRow(t *testing.T) {
	// Rows of their own, worked out on a read, said by a write or asked of one:
	// the row has no column here.
	own := map[string]bool{"Messages": true, "ToolCalls": true, "ToolCallCount": true, "ClosedCards": true, "StatusChanged": true, "IfStatus": true, "IfNoneOngoing": true, "BlockerTaskIDs": true}
	var want model.Task
	v := reflect.ValueOf(&want).Elem()
	for i := range v.NumField() {
		f, name := v.Field(i), v.Type().Field(i).Name
		if own[name] {
			continue
		}
		switch f.Interface().(type) {
		case time.Time:
			f.Set(reflect.ValueOf(at))
		case *time.Time:
			f.Set(reflect.ValueOf(&at))
		case datatypes.JSON:
			f.Set(reflect.ValueOf(datatypes.JSON(`[{"id":"a","filename":"f","mimeType":"m"}]`)))
		default:
			switch f.Kind() {
			case reflect.String:
				f.SetString(name)
			case reflect.Bool:
				f.SetBool(true)
			case reflect.Float64:
				f.SetFloat(float64(i + 1))
			case reflect.Int, reflect.Int16, reflect.Int64:
				f.SetInt(int64(i + 1))
			default:
				t.Fatalf("%s is a %s: give it a value here", name, f.Type())
			}
		}
	}
	got := FromTaskEntityToTaskModel(FromTaskModelToTaskEntity(want))
	got.Messages, got.ToolCalls = nil, nil
	g := reflect.ValueOf(got)
	for i := range v.NumField() {
		name := v.Type().Field(i).Name
		if name == "Attachments" {
			var a, b []entity.Attachment
			if err := errors.Join(json.Unmarshal(want.Attachments, &a), json.Unmarshal(got.Attachments, &b)); err != nil || !reflect.DeepEqual(a, b) {
				t.Errorf("Attachments: %s became %s, %v", want.Attachments, got.Attachments, err)
			}
			continue
		}
		if !reflect.DeepEqual(v.Field(i).Interface(), g.Field(i).Interface()) {
			t.Errorf("%s: %v became %v", name, v.Field(i).Interface(), g.Field(i).Interface())
		}
	}
}

func TestBlockersOfATask(t *testing.T) {
	if got := FromTaskEntityToTaskModel(entity.Task{BlockerTaskIDs: []int64{7}}).BlockerTaskIDs; !reflect.DeepEqual(got, []int64{7}) {
		t.Errorf("a create waits on %v, want 7", got)
	}
	got := FromTaskModelsToTaskBlockerEntities([]model.Task{{ID: 1, WorkspaceID: 2, Title: "One", Status: "ongoing", Body: "b"}})
	if want := []entity.TaskBlocker{{TaskID: 1, WorkspaceID: 2, Title: "One", Status: "ongoing"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}
