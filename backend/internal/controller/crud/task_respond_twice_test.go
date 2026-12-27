// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"
)

// The sender of a message whose answer was lost sends it again, with the key
// it had: the task keeps one, and nothing else happens to it.
func TestRespondToTask_TheSameMessageTwice(t *testing.T) {
	task := model.Task{ID: 10, WorkspaceID: 1, Status: "completed", Assignee: "agent"}
	latest := model.Task{ID: 10, WorkspaceID: 1, Status: "ongoing", Assignee: "agent"}
	setup := func(t *testing.T) *testEnv {
		e := newTestController(t)
		e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
		e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)
		return e
	}
	respond := func(e *testEnv) (*entity.RespondToTaskResponse, error) {
		return e.controller.RespondToTask(context.Background(), entity.RespondToTaskRequest{
			WorkspaceID: 1, TaskID: 10, Action: "text", Text: "hello", UserID: testUserIDStr, ClientKey: "k1",
			Attachments: []entity.Attachment{{ID: "0000000000z"}, {Data: "data1"}},
		})
	}

	t.Run("the first is kept with its key", func(t *testing.T) {
		e := setup(t)
		e.repo.EXPECT().HasMessage(gomock.Any(), int64(10), "k1").Return(false, nil)
		e.idgen.EXPECT().NextID().Return(int64(100))
		e.idgen.EXPECT().NextID().Return(int64(101))
		e.storage.EXPECT().Save(gomock.Any(), "data1").Return(nil)
		e.repo.EXPECT().PostMessage(gomock.Any(), gomock.Any(), gomock.Any(), "Status").DoAndReturn(func(_ context.Context, m model.Message, _ model.Task, _ ...string) (model.Task, error) {
			if m.ClientKey != "k1" {
				t.Errorf("kept the key %q, want k1", m.ClientKey)
			}
			return latest, nil
		})
		e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(latest, nil)
		if rs, err := respond(e); err != nil || rs.Duplicate || !rs.Reopened {
			t.Fatalf("got %+v, %v; want a message that reopened the task", rs, err)
		}
	})

	t.Run("the second writes nothing, its files included, and counts for no limit", func(t *testing.T) {
		e := setup(t)
		e.controller.(*controller).limiter = &denyMessageLimiter{}
		e.repo.EXPECT().HasMessage(gomock.Any(), int64(10), "k1").Return(true, nil)
		e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(latest, nil)
		if rs, err := respond(e); err != nil || !rs.Duplicate || rs.Reopened || rs.Task.Status != "ongoing" {
			t.Fatalf("got %+v, %v; want the task as it is, and a duplicate", rs, err)
		}
	})

	t.Run("both at once: the later one takes only its own file back", func(t *testing.T) {
		e := setup(t)
		e.repo.EXPECT().HasMessage(gomock.Any(), int64(10), "k1").Return(false, nil)
		e.idgen.EXPECT().NextID().Return(int64(100))
		e.idgen.EXPECT().NextID().Return(int64(101))
		e.storage.EXPECT().Save(gomock.Any(), "data1").Return(nil)
		e.repo.EXPECT().PostMessage(gomock.Any(), gomock.Any(), gomock.Any(), "Status").Return(model.Task{}, gorm.ErrDuplicatedKey)
		e.repo.EXPECT().HasMessage(gomock.Any(), int64(10), "k1").Return(true, nil)
		e.storage.EXPECT().Delete(storage.AttachmentKey(1, 10, monoflake.ID(100).String())).Return(nil)
		e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{}, errDBDown)
		if rs, err := respond(e); err != nil || !rs.Duplicate || rs.Task.Status != "completed" {
			t.Fatalf("got %+v, %v; want a duplicate, with the task as first read", rs, err)
		}
	})

	// Another row of the transaction clashed: nothing was kept, so the sender
	// must not be told it was.
	t.Run("a clash that is not the message's is an error", func(t *testing.T) {
		e := setup(t)
		e.repo.EXPECT().HasMessage(gomock.Any(), int64(10), "k1").Return(false, nil).Times(2)
		e.idgen.EXPECT().NextID().Return(int64(100))
		e.idgen.EXPECT().NextID().Return(int64(101))
		e.storage.EXPECT().Save(gomock.Any(), "data1").Return(nil)
		e.repo.EXPECT().PostMessage(gomock.Any(), gomock.Any(), gomock.Any(), "Status").Return(model.Task{}, gorm.ErrDuplicatedKey)
		// No message was written, so its file goes.
		e.storage.EXPECT().Delete(storage.AttachmentKey(1, 10, monoflake.ID(100).String())).Return(nil)
		_, err := respond(e)
		wantErrIs(t, "RespondToTask", err, gorm.ErrDuplicatedKey)
	})

	t.Run("whether it came cannot be read", func(t *testing.T) {
		e := setup(t)
		e.repo.EXPECT().HasMessage(gomock.Any(), int64(10), "k1").Return(false, errDBDown)
		_, err := respond(e)
		wantErrIs(t, "RespondToTask", err, errDBDown)
	})
}
