// Copyright 2026 Contextual, Inc. https://agentrq.com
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
	if err := db.AutoMigrate(&model.Workspace{}, &model.Task{}, &model.Message{}, &model.ToolCall{}, &model.TaskStateTransition{}, &model.TaskLatency{}); err != nil {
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
