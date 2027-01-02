// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	mock_pubsub "github.com/agentrq/agentrq/backend/internal/service/mocks/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/glebarez/sqlite"
	"github.com/golang/mock/gomock"
	"gorm.io/gorm"
)

type gormConn struct{ db *gorm.DB }

func (c gormConn) Conn(ctx context.Context) *gorm.DB { return c.db.WithContext(ctx) }
func (c gormConn) Close(context.Context)             {}

// A workspace has one ongoing task, however many newer tasks it has been given
// since that one.
func TestAnOlderOngoingTaskStillCounts(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "agentrq.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Workspace{}, &model.MergedWorkspace{}, &model.Task{}, &model.Message{}, &model.ToolCall{}, &model.TaskStateTransition{}, &model.TaskLatency{}); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	rows := []model.Task{
		{ID: 10, CreatedAt: old, Status: "ongoing"},
		{ID: 11, CreatedAt: old, Status: "notstarted"},
	}
	for i := range int64(101) {
		rows = append(rows, model.Task{ID: 100 + i, CreatedAt: time.Now(), Status: "notstarted"})
	}
	for i := range rows {
		rows[i].WorkspaceID, rows[i].UserID, rows[i].Assignee = 1, testUserID, "agent"
	}
	w := activeWorkspace()
	if err := errors.Join(db.Create(&w).Error, db.Create(&rows).Error); err != nil {
		t.Fatal(err)
	}
	ps := mock_pubsub.NewMockService(gomock.NewController(t))
	ps.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil).AnyTimes()
	c := New(Params{Repository: base.New(gormConn{db: db}), PubSub: ps})
	ctx := context.Background()

	set := func(id int64) error {
		_, err := c.UpdateTaskStatus(ctx, entity.UpdateTaskStatusRequest{WorkspaceID: 1, TaskID: id, Status: "ongoing", UserID: testUserIDStr})
		return err
	}
	if err := set(11); !errors.Is(err, entity.ErrAnotherTaskOngoing) {
		t.Errorf("a status change: %v", err)
	}
	if _, err := c.RespondToTask(ctx, entity.RespondToTaskRequest{WorkspaceID: 1, TaskID: 11, Action: "allow", UserID: testUserIDStr}); !errors.Is(err, entity.ErrAnotherTaskOngoing) {
		t.Errorf("an approval: %v", err)
	}
	// The one that is ongoing is no other.
	if err := set(10); err != nil {
		t.Errorf("the ongoing task itself: %v", err)
	}
}

// A lookup that fails does not say that nothing is ongoing.
func TestAFailedOngoingLookupRefusesTheChange(t *testing.T) {
	lost := errors.New("connection lost")
	for name, run := range map[string]func(e *testEnv) error{
		"a status change": func(e *testEnv) error {
			_, err := e.controller.UpdateTaskStatus(context.Background(), entity.UpdateTaskStatusRequest{WorkspaceID: 1, TaskID: 10, Status: "ongoing", UserID: testUserIDStr})
			return err
		},
		"an approval": func(e *testEnv) error {
			_, err := e.controller.RespondToTask(context.Background(), entity.RespondToTaskRequest{WorkspaceID: 1, TaskID: 10, Action: "allow", UserID: testUserIDStr})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newTestController(t)
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil).AnyTimes()
			e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 1, Status: "notstarted", Assignee: "agent"}, nil).AnyTimes()
			e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 1, Status: "notstarted", Assignee: "agent"}, nil).AnyTimes()
			e.repo.EXPECT().ListTasks(gomock.Any(), gomock.Any(), testUserID).Return(nil, lost)
			if err := run(e); !errors.Is(err, lost) {
				t.Errorf("got %v", err)
			}
		})
	}
}

// A refusal names the ongoing task that changed last and counts the others,
// whichever server is asked, and says nothing of another account's tasks.
func TestARefusalNamesTheTaskInTheWay(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "agentrq.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Workspace{}, &model.MergedWorkspace{}, &model.Task{}, &model.Message{}, &model.ToolCall{}, &model.TaskStateTransition{}, &model.TaskLatency{}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	task := func(id, uid int64, status, title string, ago time.Duration) model.Task {
		return model.Task{ID: id, WorkspaceID: 1, UserID: uid, Assignee: "agent", Status: status, Title: title, CreatedAt: now.Add(-ago), UpdatedAt: now.Add(-ago)}
	}
	w := activeWorkspace()
	rows := []model.Task{
		task(10, testUserID, "notstarted", "Waiting", 0),
		task(11, testUserID, "ongoing", "The older one", time.Hour),
		task(12, testUserID+1, "ongoing", "Somebody else's", 0),
	}
	if err := errors.Join(db.Create(&w).Error, db.Create(&rows).Error); err != nil {
		t.Fatal(err)
	}
	ps := mock_pubsub.NewMockService(gomock.NewController(t))
	ps.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil).AnyTimes()
	server := func() Controller { return New(Params{Repository: base.New(gormConn{db: db}), PubSub: ps}) }
	one, two := server(), server()
	ctx := context.Background()

	refused := func(c Controller, id int64) entity.OngoingTaskError {
		t.Helper()
		_, err := c.UpdateTaskStatus(ctx, entity.UpdateTaskStatusRequest{WorkspaceID: 1, TaskID: id, Status: "ongoing", UserID: testUserIDStr})
		var got *entity.OngoingTaskError
		if !errors.As(err, &got) || !errors.Is(err, entity.ErrAnotherTaskOngoing) || err.Error() != entity.ErrAnotherTaskOngoing.Error() {
			t.Fatalf("err = %v", err)
		}
		return *got
	}

	if got, want := refused(one, 10), (entity.OngoingTaskError{WorkspaceID: 1, TaskID: 11, Title: "The older one"}); got != want {
		t.Errorf("one in the way: %+v, want %+v", got, want)
	}

	newer := []model.Task{task(13, testUserID, "ongoing", "The newest one", time.Minute), task(14, testUserID, "ongoing", "In between", 2*time.Minute)}
	if err := db.Create(&newer).Error; err != nil {
		t.Fatal(err)
	}
	if got, want := refused(two, 10), (entity.OngoingTaskError{WorkspaceID: 1, TaskID: 13, Title: "The newest one", More: 2}); got != want {
		t.Errorf("several in the way, on the other server: %+v, want %+v", got, want)
	}
	// A task already ongoing is not counted against itself.
	if got, want := refused(one, 13), (entity.OngoingTaskError{WorkspaceID: 1, TaskID: 14, Title: "In between", More: 1}); got != want {
		t.Errorf("starting an ongoing task again: %+v, want %+v", got, want)
	}
}
