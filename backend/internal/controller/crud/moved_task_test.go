// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// changedAsRead has a task's status change between a read of it and the write
// that follows.
type changedAsRead struct {
	base.Repository
	change func()
}

func (r changedAsRead) GetTaskRow(ctx context.Context, workspaceID, taskID, userID int64) (model.Task, error) {
	m, err := r.Repository.GetTaskRow(ctx, workspaceID, taskID, userID)
	r.change()
	return m, err
}

// Whether a move starts a task over is decided by the row as it is written: the
// agent it leaves may close it, or take it up, as it is moved.
func TestAMoveRestartsByTheTaskAsItIsWritten(t *testing.T) {
	for name, c := range map[string]struct {
		read, written, want string
		restarted           bool
	}{
		"completed as it moved": {read: "ongoing", written: "completed", want: "completed"},
		"blocked as it moved":   {read: "ongoing", written: "blocked", want: "blocked"},
		"taken up as it moved":  {read: "notstarted", written: "ongoing", want: "notstarted", restarted: true},
	} {
		t.Run(name, func(t *testing.T) {
			db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "t.db")), &gorm.Config{TranslateError: true})
			if err != nil {
				t.Fatal(err)
			}
			if err := db.AutoMigrate(&model.Workspace{}, &model.MergedWorkspace{}, &model.Task{}, &model.Message{}, &model.ToolCall{}, &model.TaskStateTransition{},
				&model.TaskLatency{}, &model.SlackTaskThread{}, &model.TaskAgentSession{}, &model.PanoDocTask{}); err != nil {
				t.Fatal(err)
			}
			for _, row := range []any{
				&model.Workspace{ID: 1, UserID: 7, Name: "one"},
				&model.Workspace{ID: 2, UserID: 7, Name: "two"},
				&model.Task{ID: 10, WorkspaceID: 1, UserID: 7, Status: c.read, Assignee: "agent", CreatedAt: time.Now()},
			} {
				if err := db.Create(row).Error; err != nil {
					t.Fatal(err)
				}
			}
			repo := changedAsRead{Repository: base.New(&realDB{db: db}), change: func() {
				if err := db.Model(&model.Task{ID: 10}).Update("status", c.written).Error; err != nil {
					t.Error(err)
				}
			}}
			ctrl := New(Params{IDGen: &seqIDGen{n: 1000}, Repository: repo, PubSub: &taskUpdates{}})

			res, err := ctrl.MoveTask(context.Background(), entity.MoveTaskRequest{WorkspaceID: 1, TaskID: 10, DestinationWorkspaceID: 2, UserID: monoflake.ID(7).String()})
			if err != nil {
				t.Fatal(err)
			}
			var stored model.Task
			if err := db.Take(&stored, 10).Error; err != nil {
				t.Fatal(err)
			}
			if stored.Status != c.want || stored.WorkspaceID != 2 || res.Restarted != c.restarted {
				t.Errorf("stored %q in %d, restarted %v; want %q in 2, %v", stored.Status, stored.WorkspaceID, res.Restarted, c.want, c.restarted)
			}
		})
	}
}
