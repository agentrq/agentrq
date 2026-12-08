// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package livestream

import (
	"context"
	"slices"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// fakeTaskListeners records the changes it is told of.
type fakeTaskListeners struct {
	listening bool
	changes   [][3]int64
}

func (f *fakeTaskListeners) Listening() bool { return f.listening }

func (f *fakeTaskListeners) TaskChanged(workspaceID, taskID, delegatedBy int64) {
	f.changes = append(f.changes, [3]int64{workspaceID, taskID, delegatedBy})
}

// A task's own change and a message in it, a question of its agent included,
// reach the supervisor's listens with the workspace that delegated the task.
func TestNotifyTaskListeners(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Task{}, &model.Message{}); err != nil {
		t.Fatal(err)
	}
	const supervisor, task, message, question = int64(77), int64(101), int64(201), int64(202)
	for _, row := range []any{
		&model.Task{ID: task, WorkspaceID: memParent, UserID: memUser, Title: "a task", Status: "ongoing", CreatedByWorkspaceID: supervisor},
		&model.Message{ID: message, TaskID: task, UserID: memUser, Sender: "agent", Text: "done"},
		&model.Message{ID: question, TaskID: task, UserID: memUser, Sender: "agent", Text: "Allow Bash?", Metadata: []byte(`{"type":"permission_request","status":"pending"}`)},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	repo := base.New(sqliteConn{db: db})

	ev := func(r entity.ResourceType, a entity.Action, id int64) entity.CRUDEvent {
		return entity.CRUDEvent{WorkspaceID: memParent, UserID: memUser, ResourceType: r, Action: a, ResourceID: id}
	}
	changed := [][3]int64{{memParent, task, supervisor}}
	for _, tc := range []struct {
		name string
		ev   entity.CRUDEvent
		want [][3]int64
	}{
		{"status changed", ev(entity.ResourceTask, entity.ActionTaskUpdate, task), changed},
		{"completed", ev(entity.ResourceTask, entity.ActionTaskComplete, task), changed},
		{"new message", ev(entity.ResourceMessage, entity.ActionMessageCreate, message), changed},
		{"permission request", ev(entity.ResourceMessage, entity.ActionMessageCreate, question), changed},
		{"permission answered", ev(entity.ResourceMessage, entity.ActionMessageUpdate, question), changed},
		// Its row is gone: the event names its workspace, and nobody delegated it any more.
		{"deleted", ev(entity.ResourceTask, entity.ActionTaskDelete, 999), [][3]int64{{memParent, 999, 0}}},
		// The listens on the workspace it left hear of it too, once.
		{"moved", entity.CRUDEvent{WorkspaceID: memParent, FromWorkspaceID: 55, UserID: memUser, ResourceType: entity.ResourceTask, Action: entity.ActionTaskMove, ResourceID: task},
			[][3]int64{{memParent, task, supervisor}, {55, task, supervisor}}},
		{"moved back before the event was read", entity.CRUDEvent{WorkspaceID: 55, FromWorkspaceID: memParent, UserID: memUser, ResourceType: entity.ResourceTask, Action: entity.ActionTaskMove, ResourceID: task}, changed},
		{"message that is gone", ev(entity.ResourceMessage, entity.ActionMessageCreate, 999), nil},
		{"not a task", ev(entity.ResourceWorkspace, entity.ActionWorkspaceUpdate, memParent), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listeners := &fakeTaskListeners{listening: true}
			NotifyTaskListeners(context.Background(), repo, listeners, tc.ev)
			if !slices.Equal(listeners.changes, tc.want) {
				t.Errorf("changes = %v, want %v", listeners.changes, tc.want)
			}
		})
	}
}

// Nobody listening, nothing read: a nil repository would panic otherwise.
func TestNotifyTaskListeners_ReadsNothingWhileNobodyListens(t *testing.T) {
	listeners := &fakeTaskListeners{}
	NotifyTaskListeners(context.Background(), nil, listeners, entity.CRUDEvent{ResourceType: entity.ResourceMessage, ResourceID: 1})
	if listeners.changes != nil {
		t.Errorf("changes = %v, want none", listeners.changes)
	}
}
