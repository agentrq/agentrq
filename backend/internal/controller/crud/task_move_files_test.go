// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
	"github.com/golang/mock/gomock"
)

// mvOther is a workspace of the account unrelated to the fork fixture's.
const mvOther = int64(30)

func newMoveEnv(t *testing.T) *forkTaskEnv {
	t.Helper()
	e := newForkTaskEnv(t)
	if err := e.db.Create(&model.Workspace{ID: mvOther, CreatedAt: time.Now(), UserID: testUserID, Name: "ops"}).Error; err != nil {
		t.Fatal(err)
	}
	store, err := storage.NewNestedPublic(t.TempDir(), "https://files.example")
	if err != nil {
		t.Fatal(err)
	}
	e.c.storage, e.store = store, store
	return e
}

// A task moved to an unrelated workspace takes its files along, the task's
// and its messages': they open from there, their links name where they are
// now, and nothing is left under the workspace it left, which deletes what it
// keeps when it is deleted.
func TestMoveTask_TakesItsFilesAlong(t *testing.T) {
	e := newMoveEnv(t)
	created, err := e.c.CreateTask(e.ctx, entity.CreateTaskRequest{UserID: testUserIDStr, Task: entity.Task{
		WorkspaceID: fkParent, Title: "fix it", Body: "the bug", Assignee: "agent", CreatedBy: "human",
		Attachments: []entity.Attachment{file("spec.txt", "the spec")},
	}})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	task := created.Task
	replied, err := e.c.ReplyToTask(e.ctx, entity.ReplyToTaskRequest{WorkspaceID: fkParent, TaskID: task.ID, UserID: testUserIDStr, Text: "a log", Attachments: []entity.Attachment{file("log.txt", "the log")}})
	if err != nil {
		t.Fatalf("reply: %v", err)
	}
	ids := map[string]string{task.Attachments[0].ID: "the spec"}
	for _, m := range replied.Task.Messages {
		for _, a := range m.Attachments {
			ids[a.ID] = "the log"
		}
	}

	moved, err := e.c.MoveTask(e.ctx, entity.MoveTaskRequest{WorkspaceID: fkParent, TaskID: task.ID, DestinationWorkspaceID: mvOther, UserID: testUserIDStr, OnlyNotStarted: true})
	if err != nil {
		t.Fatalf("move: %v", err)
	}
	for id, want := range ids {
		if got := e.attachment(t, mvOther, task.ID, id); string(got) != want {
			t.Errorf("file %s from its new workspace: %q, want %q", id, got, want)
		}
		if _, err := e.store.LoadRaw(storage.AttachmentKey(fkParent, task.ID, id)); err == nil {
			t.Errorf("file %s is still kept under the workspace it left", id)
		}
	}
	if url := moved.Task.Attachments[0].URL; !strings.HasSuffix(url, storage.AttachmentKey(mvOther, task.ID, task.Attachments[0].ID)) {
		t.Errorf("the moved task's file links to %s", url)
	}
}

// moveRaceRepo is the repository with an agent's write landing right after the
// move's read of the task.
type moveRaceRepo struct {
	base.Repository
	race func()
}

func (r *moveRaceRepo) GetTaskRow(ctx context.Context, workspaceID, taskID, userID int64) (model.Task, error) {
	t, err := r.Repository.GetTaskRow(ctx, workspaceID, taskID, userID)
	r.race()
	return t, err
}

// The supervisor's move checks the task again as it writes: one an agent took
// up, or another move took away, since it was read stays where it is, and
// its files with it.
func TestMoveTask_LosesARaceItWouldOtherwiseWin(t *testing.T) {
	for _, tc := range []struct {
		name   string
		column string
		value  any
		in     int64
		want   func(error) bool
	}{
		{"an agent took it up", "status", "ongoing", fkParent, func(err error) bool {
			var refused *entity.MoveTaskError
			return errors.As(err, &refused) && refused.Message == "only a not started task moves: this one is ongoing"
		}},
		{"another move took it", "workspace_id", fkFork, fkFork, func(err error) bool { return errors.Is(err, base.ErrNotFound) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newMoveEnv(t)
			created, err := e.c.CreateTask(e.ctx, entity.CreateTaskRequest{UserID: testUserIDStr, Task: entity.Task{
				WorkspaceID: fkParent, Title: "fix it", Assignee: "agent", CreatedBy: "human",
				Attachments: []entity.Attachment{file("spec.txt", "the spec")},
			}})
			if err != nil {
				t.Fatalf("create: %v", err)
			}
			id := created.Task.ID
			e.c.repository = &moveRaceRepo{Repository: e.c.repository, race: func() {
				if err := e.db.Model(&model.Task{}).Where("id = ?", id).Update(tc.column, tc.value).Error; err != nil {
					t.Fatal(err)
				}
			}}

			_, err = e.c.MoveTask(e.ctx, entity.MoveTaskRequest{WorkspaceID: fkParent, TaskID: id, DestinationWorkspaceID: mvOther, UserID: testUserIDStr, OnlyNotStarted: true})

			if !tc.want(err) {
				t.Fatalf("the move answered %v", err)
			}
			var row model.Task
			e.db.First(&row, id)
			if row.WorkspaceID != tc.in {
				t.Errorf("the task is in %d, want %d", row.WorkspaceID, tc.in)
			}
			spec := created.Task.Attachments[0].ID
			if _, err := e.store.LoadRaw(storage.AttachmentKey(mvOther, id, spec)); err == nil {
				t.Error("a copy of its file was left under the workspace it never reached")
			}
			if _, err := e.store.LoadRaw(storage.AttachmentKey(fkParent, id, spec)); err != nil {
				t.Errorf("its file is gone: %v", err)
			}
		})
	}
}

// Only an archived workspace, on either side, is a refusal that says why; a
// failed lookup stays an error, which the API answers without its text.
func TestMoveTask_OnlyAnArchivedWorkspaceIsARefusal(t *testing.T) {
	archived := time.Now()
	boom := errors.New("dial tcp 10.0.0.1:5432: connection refused")
	for _, tc := range []struct {
		name     string
		src, dst func(e *testEnv)
		check    func(error) bool
	}{
		{"an archived source", func(e *testEnv) {
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(model.Workspace{ID: 1, UserID: testUserID, ArchivedAt: &archived}, nil)
		}, func(*testEnv) {}, func(err error) bool {
			var refused *entity.MoveTaskError
			return errors.As(err, &refused) && refused.Message == "the workspace it is in is archived and read-only"
		}},
		{"a failed destination lookup", func(e *testEnv) {
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
		}, func(e *testEnv) {
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(2), testUserID).Return(model.Workspace{}, boom)
		}, func(err error) bool {
			var refused *entity.MoveTaskError
			return errors.Is(err, boom) && !errors.As(err, &refused)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newTestController(t)
			tc.src(e)
			tc.dst(e)
			_, err := e.controller.MoveTask(context.Background(), entity.MoveTaskRequest{WorkspaceID: 1, TaskID: 10, DestinationWorkspaceID: 2, UserID: testUserIDStr})
			if !tc.check(err) {
				t.Errorf("answered %v", err)
			}
		})
	}
}

// expectMoveUpTo answers a move of task 10 from workspace 1 to 2 up to the
// listing of its files.
func expectMoveUpTo(e *testEnv) {
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(2), testUserID).Return(model.Workspace{ID: 2, UserID: testUserID}, nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 1, UserID: testUserID, Status: "notstarted"}, nil)
}

// A move whose files cannot be listed or copied fails before the task moves,
// and takes back the copies it made.
func TestMoveTask_AFailedFileCopyMovesNothing(t *testing.T) {
	boom := errors.New("disk full")
	t.Run("listing", func(t *testing.T) {
		e := newTestController(t)
		expectMoveUpTo(e)
		e.repo.EXPECT().GetTaskAttachments(gomock.Any(), int64(10)).Return(nil, boom)
		if _, err := e.controller.MoveTask(context.Background(), entity.MoveTaskRequest{WorkspaceID: 1, TaskID: 10, DestinationWorkspaceID: 2, UserID: testUserIDStr}); !errors.Is(err, boom) {
			t.Errorf("answered %v, want %v", err, boom)
		}
	})
	t.Run("copying", func(t *testing.T) {
		e := newTestController(t)
		expectMoveUpTo(e)
		e.repo.EXPECT().GetTaskAttachments(gomock.Any(), int64(10)).Return([]model.TaskAttachment{
			{TaskID: 10, ID: "legacy"}, {TaskID: 10, ID: "a"}, {TaskID: 10, ID: "b"},
		}, nil)
		// One kept under its bare id is found from anywhere and stays.
		e.storage.EXPECT().LoadRaw(storage.AttachmentKey(1, 10, "legacy")).Return(nil, errors.New("not found"))
		e.storage.EXPECT().LoadRaw(storage.AttachmentKey(1, 10, "a")).Return([]byte("a"), nil)
		e.storage.EXPECT().LoadRaw(storage.AttachmentKey(1, 10, "b")).Return([]byte("b"), nil)
		e.storage.EXPECT().Save(storage.AttachmentKey(2, 10, "a"), gomock.Any()).Return(nil)
		e.storage.EXPECT().Save(storage.AttachmentKey(2, 10, "b"), gomock.Any()).Return(boom)
		e.storage.EXPECT().Delete(storage.AttachmentKey(2, 10, "a")).Return(nil)
		if _, err := e.controller.MoveTask(context.Background(), entity.MoveTaskRequest{WorkspaceID: 1, TaskID: 10, DestinationWorkspaceID: 2, UserID: testUserIDStr}); !errors.Is(err, boom) {
			t.Errorf("answered %v, want %v", err, boom)
		}
	})
	t.Run("the move itself", func(t *testing.T) {
		e := newTestController(t)
		expectMoveUpTo(e)
		e.repo.EXPECT().GetTaskAttachments(gomock.Any(), int64(10)).Return([]model.TaskAttachment{{TaskID: 10, ID: "a"}}, nil)
		e.storage.EXPECT().LoadRaw(storage.AttachmentKey(1, 10, "a")).Return([]byte("a"), nil)
		e.storage.EXPECT().Save(storage.AttachmentKey(2, 10, "a"), gomock.Any()).Return(nil)
		e.repo.EXPECT().UpdateTaskIf(gomock.Any(), gomock.Any(), gomock.Any(), "WorkspaceID", "SortOrder").Return(model.Task{}, boom)
		e.storage.EXPECT().Delete(storage.AttachmentKey(2, 10, "a")).Return(nil)
		if _, err := e.controller.MoveTask(context.Background(), entity.MoveTaskRequest{WorkspaceID: 1, TaskID: 10, DestinationWorkspaceID: 2, UserID: testUserIDStr}); !errors.Is(err, boom) {
			t.Errorf("answered %v, want %v", err, boom)
		}
	})
}
