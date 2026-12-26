// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

var (
	ftNow    = time.Now().UTC().Truncate(time.Second)
	ftBefore = ftNow.Add(-90 * 24 * time.Hour)
	ftOld    = ftBefore.Add(-time.Second)
)

// rowsByTable are everyRow's rows as "Table row", sorted.
func rowsByTable(t *testing.T, db *gorm.DB) []string {
	t.Helper()
	var out []string
	for table, rows := range everyRow(t, db) {
		for _, row := range rows {
			out = append(out, table+" "+row)
		}
	}
	slices.Sort(out)
	return out
}

// seedFinished makes the account's tasks, one for each reason to stay and
// two that go, 1 and 2, each with a message, a tool call and a move.
func seedFinished(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, task := range []struct {
		id, user               int64
		status                 string
		row, message, toolCall time.Time
	}{
		{1, delUser, "completed", ftOld, ftOld, ftOld},
		{2, delUser, "rejected", ftOld, ftOld, ftOld},
		{3, delUser, "completed", ftBefore, ftOld, ftOld},
		{4, delUser, "completed", ftOld, ftBefore, ftOld},
		{5, delUser, "completed", ftOld, ftOld, ftBefore},
		{6, delUser, "notstarted", ftOld, ftOld, ftOld},
		{7, delUser, "ongoing", ftOld, ftOld, ftOld},
		{8, delUser, "blocked", ftOld, ftOld, ftOld},
		{9, delUser, "cron", ftOld, ftOld, ftOld},
		{10, delOther, "completed", ftOld, ftOld, ftOld},
	} {
		// In the server's own zone, as it writes them.
		mustCreate(t, db, &model.Task{ID: task.id, UserID: task.user, WorkspaceID: task.user, Title: "t", Status: task.status, CreatedAt: ftOld.Local(), UpdatedAt: task.row.Local()})
		mustCreate(t, db, &model.Message{ID: 10 * task.id, TaskID: task.id, UserID: task.user, Sender: "agent", CreatedAt: task.message.Local()})
		mustCreate(t, db, &model.ToolCall{ID: 10 * task.id, TaskID: task.id, WorkspaceID: task.user, CreatedAt: task.toolCall.Local()})
		mustCreate(t, db, &model.TaskStateTransition{ID: 10 * task.id, TaskID: task.id, UserID: task.user, WorkspaceID: task.user, CreatedAt: ftOld.Local()})
	}
}

func finishedIDs(t *testing.T, r Repository, after int64, limit int) []int64 {
	t.Helper()
	tasks, err := r.ListFinishedTasks(context.Background(), delUser, ftBefore, after, limit)
	if err != nil {
		t.Fatal(err)
	}
	ids := []int64{}
	for _, task := range tasks {
		if task.WorkspaceID != delUser {
			t.Errorf("task %d is listed in workspace %d", task.ID, task.WorkspaceID)
		}
		ids = append(ids, task.ID)
	}
	return ids
}

// Of every table, only the rows of a finished task that nobody touched since
// go: a workspace, an open task, a doc, a memory, a skill and all else stay as
// they are, column for column.
func TestDeleteFinishedTask_LeavesEveryOtherRow(t *testing.T) {
	forEachKept(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		migrateAll(t, db)
		seedAccount(t, db, delUser, "a")
		seedAccount(t, db, delOther, "b")
		before := rowsByTable(t, db)
		if len(before) < 2*len(model.Migrated()) {
			t.Fatalf("%d rows of %d tables: one is empty", len(before), len(model.Migrated()))
		}
		seedFinished(t, db)
		all := rowsByTable(t, db)

		if n, err := r.CountFinishedTasks(ctx, delUser, ftBefore); err != nil || n != 2 {
			t.Errorf("counted %d, %v, want 2", n, err)
		}
		if got := finishedIDs(t, r, 0, 10); !slices.Equal(got, []int64{1, 2}) {
			t.Errorf("listed %v", got)
		}
		if got := finishedIDs(t, r, 0, 1); !slices.Equal(got, []int64{1}) {
			t.Errorf("listed %v, at most 1", got)
		}
		if got := finishedIDs(t, r, 1, 10); !slices.Equal(got, []int64{2}) {
			t.Errorf("listed %v after 1", got)
		}
		// Asked for each by name, only the two go.
		for id := int64(1); id <= 10; id++ {
			err := r.DeleteFinishedTask(ctx, delUser, id, delUser, ftBefore)
			if gone := id <= 2; gone != (err == nil) || !gone && !errors.Is(err, ErrNotFound) {
				t.Errorf("deleting task %d: %v", id, err)
			}
		}
		if err := r.DeleteFinishedTask(ctx, delUser, 1, delUser, ftBefore); !errors.Is(err, ErrNotFound) {
			t.Errorf("deleted twice: %v", err)
		}

		left := rowsByTable(t, db)
		var gone []string
		for _, row := range all {
			if !slices.Contains(left, row) {
				gone = append(gone, row[:strings.IndexByte(row, ' ')])
			}
		}
		if want := []string{"Message", "Message", "Task", "Task", "TaskStateTransition", "TaskStateTransition", "ToolCall", "ToolCall"}; !slices.Equal(gone, want) {
			t.Errorf("gone, or changed: %v, want %v", gone, want)
		}
		if len(left) != len(all)-8 {
			t.Errorf("%d rows left of %d", len(left), len(all))
		}
	})
}

// A task touched between being listed and being deleted stays, whoever got
// its row first.
func TestDeleteFinishedTask_WaitsForWhoTouchesIt(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		seedFinished(t, db)
		tx := db.Begin()
		if err := tx.Create(&model.Message{ID: 99, TaskID: 1, UserID: delUser, Sender: "agent", CreatedAt: time.Now()}).Error; err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- r.DeleteFinishedTask(context.Background(), delUser, 1, delUser, ftBefore) }()
		select {
		case err := <-done:
			t.Errorf("deleted while a message was being written: %v", err)
		case <-time.After(300 * time.Millisecond):
		}
		if err := tx.Commit().Error; err != nil {
			t.Fatal(err)
		}
		if err := <-done; !errors.Is(err, ErrNotFound) {
			t.Errorf("deleting a task just written to: %v", err)
		}
		if n := countRows(db, &model.Message{}, "task_id = 1"); n != 2 {
			t.Errorf("%d messages, want both", n)
		}
	})
}

// A refusing hook, or a failing read, deletes nothing.
func TestDeleteFinishedTask_IsAllOrNothing(t *testing.T) {
	rec := &hookRec{}
	db, r := hooked(t, rec)
	ctx := context.Background()
	seedFinished(t, db)
	all := rowsByTable(t, db)
	for _, fail := range []string{"TaskDeleting", "TasksDeleted"} {
		rec.fail = fail
		if err := r.DeleteFinishedTask(ctx, delUser, 1, delUser, ftBefore); !errors.Is(err, errHook) {
			t.Errorf("%s refusing: %v", fail, err)
		}
	}
	rec.fail = ""
	for _, table := range []string{"tasks", "messages", "tool_calls"} {
		name := "fail_" + table
		failing := func(tx *gorm.DB) {
			if tx.Statement.Table == table {
				_ = tx.AddError(errHook)
			}
		}
		if err := db.Callback().Query().Before("gorm:query").Register(name, failing); err != nil {
			t.Fatal(err)
		}
		if err := r.DeleteFinishedTask(ctx, delUser, 1, delUser, ftBefore); !errors.Is(err, errHook) {
			t.Errorf("%s not read: %v", table, err)
		}
		if err := db.Callback().Query().Remove(name); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Callback().Update().Before("gorm:update").Register("fail_lock", func(tx *gorm.DB) { _ = tx.AddError(errHook) }); err != nil {
		t.Fatal(err)
	}
	if err := r.DeleteFinishedTask(ctx, delUser, 1, delUser, ftBefore); !errors.Is(err, errHook) {
		t.Errorf("the lock refused: %v", err)
	}
	if err := db.Callback().Update().Remove("fail_lock"); err != nil {
		t.Fatal(err)
	}
	if left := rowsByTable(t, db); !slices.Equal(left, all) {
		t.Error("a deletion that failed changed something")
	}
	rec.took()
	if err := r.DeleteFinishedTask(ctx, delUser, 1, delUser, ftBefore); err != nil {
		t.Fatal(err)
	}
	if got := rec.took(); got != "TaskDeleting [1] 1000; TasksDeleted [1]; after TaskDeleting; after TasksDeleted" {
		t.Errorf("deleting ran %q", got)
	}
}
