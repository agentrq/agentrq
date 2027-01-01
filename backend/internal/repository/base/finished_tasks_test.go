// Copyright 2027 Contextual, Inc. https://agentrq.com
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
		{11, delUser, "completed", ftOld, ftOld, ftOld}, // its plan was revised
		{12, delUser, "completed", ftOld, ftOld, ftOld}, // a doc's item is assigned to it
	} {
		// In the server's own zone, as it writes them.
		mustCreate(t, db, &model.Task{ID: task.id, UserID: task.user, WorkspaceID: task.user, Title: "t", Status: task.status, CreatedAt: ftOld.Local(), UpdatedAt: task.row.Local()})
		mustCreate(t, db, &model.Message{ID: 10 * task.id, TaskID: task.id, UserID: task.user, Sender: "agent", CreatedAt: task.message.Local()})
		mustCreate(t, db, &model.ToolCall{ID: 10 * task.id, TaskID: task.id, WorkspaceID: task.user, CreatedAt: task.toolCall.Local()})
		mustCreate(t, db, &model.TaskStateTransition{ID: 10 * task.id, TaskID: task.id, UserID: task.user, WorkspaceID: task.user, CreatedAt: ftOld.Local()})
	}
	for id, at := range map[int64]time.Time{1: ftOld, 11: ftBefore} {
		mustCreate(t, db, &model.TaskPlan{ID: id, CreatedAt: ftOld.Local(), UpdatedAt: at.UTC(), Content: "[]"})
	}
	mustCreate(t, db, &model.PanoDocTask{ID: 120, UserID: delUser, DocID: 1, TaskID: 12, WorkspaceID: delUser, CreatedAt: ftOld.Local()})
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
		// Neither imported anything lately: that touches all an account has.
		if err := db.Model(&model.AccountImport{}).Where("1 = 1").Update("imported_at", ftOld).Error; err != nil {
			t.Fatal(err)
		}
		before := rowsByTable(t, db)
		if len(before) < 2*len(model.Migrated()) {
			t.Fatalf("%d rows of %d tables: one is empty", len(before), len(model.Migrated()))
		}
		seedFinished(t, db)
		all := rowsByTable(t, db)

		if n, err := r.CountFinishedTasks(ctx, delUser, ftBefore, nil); err != nil || n != 2 {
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
		docs, err := r.GetPanoDocsStamp(ctx)
		if err != nil {
			t.Fatal(err)
		}
		// Asked for each by name, only the two go.
		for id := int64(1); id <= 12; id++ {
			_, err := r.DeleteFinishedTask(ctx, delUser, id, delUser, ftBefore, docs)
			if gone := id <= 2; gone != (err == nil) || !gone && !errors.Is(err, ErrNotFound) {
				t.Errorf("deleting task %d: %v", id, err)
			}
		}
		if _, err := r.DeleteFinishedTask(ctx, delUser, 1, delUser, ftBefore, docs); !errors.Is(err, ErrNotFound) {
			t.Errorf("deleted twice: %v", err)
		}

		left := rowsByTable(t, db)
		var gone []string
		for _, row := range all {
			if !slices.Contains(left, row) {
				gone = append(gone, row[:strings.IndexByte(row, ' ')])
			}
		}
		if want := []string{"Message", "Message", "Task", "Task", "TaskPlan", "TaskStateTransition", "TaskStateTransition", "ToolCall", "ToolCall"}; !slices.Equal(gone, want) {
			t.Errorf("gone, or changed: %v, want %v", gone, want)
		}
		if len(left) != len(all)-9 {
			t.Errorf("%d rows left of %d", len(left), len(all))
		}
	})
}

// A task somebody is writing to as it is deleted stays.
func TestDeleteFinishedTask_GivesWayToAMessage(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		seedFinished(t, db)
		tx := db.Begin()
		if err := tx.Create(&model.Message{ID: 99, TaskID: 1, UserID: delUser, Sender: "agent", CreatedAt: time.Now()}).Error; err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() {
			_, err := r.DeleteFinishedTask(context.Background(), delUser, 1, delUser, ftBefore, model.DocsStamp{})
			done <- err
		}()
		select {
		case err := <-done:
			// On Postgres, at once.
			if !errors.Is(err, ErrNotFound) {
				t.Errorf("while a message was being written: %v", err)
			}
			done <- err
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

// Whoever answers a card of the task holds the message, then writes to the
// task. The deletion gives way, and neither fails.
func TestDeleteFinishedTask_GivesWayToAnAnswer(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		seedFinished(t, db)
		done := make(chan error, 1)
		err := r.AnswerCard(context.Background(), 1, 10, func(model.Message) (model.Message, []byte, error) {
			go func() {
				_, err := r.DeleteFinishedTask(context.Background(), delUser, 1, delUser, ftBefore, model.DocsStamp{})
				done <- err
			}()
			select {
			case err := <-done:
				done <- err
			case <-time.After(300 * time.Millisecond):
			}
			return model.Message{ID: 99, TaskID: 1, UserID: delUser, Sender: "human", CreatedAt: time.Now()}, []byte("true"), nil
		})
		if err != nil {
			t.Errorf("the answer: %v", err)
		}
		if err := <-done; !errors.Is(err, ErrNotFound) {
			t.Errorf("deleting a task just answered: %v", err)
		}
		if n := countRows(db, &model.Message{}, "task_id = 1"); n != 2 {
			t.Errorf("%d messages, want both", n)
		}
	})
}

// A workspace's id reset holds every task and then their messages: neither a
// deletion nor an edit that holds a message waits for it, which would end in a
// deadlock.
func TestWhoHoldsTheTasksFirstIsNotWaitedFor(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		if db.Name() != "postgres" {
			t.Skip("SQLite has one writer")
		}
		migrateAll(t, db)
		seedFinished(t, db)
		ctx := context.Background()
		tx := db.Begin()
		defer tx.Rollback()
		if err := tx.Model(&model.Task{}).Where("id = 1").UpdateColumn("workspace_id", 5).Error; err != nil {
			t.Fatal(err)
		}
		if _, err := r.DeleteFinishedTask(ctx, delUser, 1, delUser, ftBefore, model.DocsStamp{}); !errors.Is(err, ErrNotFound) {
			t.Errorf("deleting: %v", err)
		}
		if err := r.EditMessage(ctx, 1, 10, func(model.Message) (string, []byte, error) { return "new", []byte("{}"), nil }); err != nil {
			t.Errorf("editing: %v", err)
		}
		if err := tx.Model(&model.Message{}).Where("task_id = 1").UpdateColumn("by_workspace_id", 5).Error; err != nil {
			t.Errorf("the reset: %v", err)
		}
	})
}

// A person deleting the same task takes its rows first and the task last, the
// other way round: the deletion of an old task takes all of them at once or
// leaves it, or the two deadlock.
func TestDeleteFinishedTask_GivesWayToAPersonsDeletion(t *testing.T) {
	for _, row := range []any{&model.ToolCall{}, &model.TaskStateTransition{}, &model.TaskPlan{}, &model.TaskAgentSession{}, &model.SlackTaskThread{}} {
		forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
			if db.Name() != "postgres" {
				t.Skip("SQLite has one writer")
			}
			migrateAll(t, db)
			seedFinished(t, db)
			mustCreate(t, db, &model.TaskAgentSession{ID: 1, UpdatedAt: ftOld.Local()})
			mustCreate(t, db, &model.SlackTaskThread{TaskID: 1, WorkspaceID: delUser})
			// No message: nothing is locked before what the person holds.
			if err := db.Where("task_id = 1").Delete(&model.Message{}).Error; err != nil {
				t.Fatal(err)
			}
			key := "task_id = 1"
			switch row.(type) {
			case *model.TaskPlan, *model.TaskAgentSession:
				key = "id = 1"
			}
			tx := db.Begin()
			defer tx.Rollback()
			if err := tx.Where(key).Delete(row).Error; err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() {
				_, err := r.DeleteFinishedTask(context.Background(), delUser, 1, delUser, ftBefore, model.DocsStamp{})
				done <- err
			}()
			select {
			case err := <-done:
				done <- err
			case <-time.After(300 * time.Millisecond):
			}
			if err := tx.Where("id = 1").Delete(&model.Task{}).Error; err != nil {
				// Foreign keys keep a task with tool calls: the person's own
				// statement is refused at once, which is no deadlock.
				if strings.Contains(err.Error(), "deadlock") {
					t.Errorf("%T: the person's deletion: %v", row, err)
				}
			}
			if err := <-done; !errors.Is(err, ErrNotFound) {
				t.Errorf("%T: deleting a task being deleted: %v", row, err)
			}
		})
	}
}

// An edit in place of a message counts as touching its finished task, and
// moves no task still worked on or just finished.
func TestAnEditOfAMessageTouchesItsFinishedTask(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		ctx := context.Background()
		recent := time.Now().Add(-30 * time.Minute).Truncate(time.Second)
		edits := map[string]func(task, message int64) error{
			"EditMessage": func(task, message int64) error {
				return r.EditMessage(ctx, task, message, func(model.Message) (string, []byte, error) { return "new", []byte("{}"), nil })
			},
			"MergeMessageMetadata": func(task, message int64) error {
				_, err := r.MergeMessageMetadata(ctx, task, message, func(map[string]any) error { return nil })
				return err
			},
			"UpdateMessageMetadata": func(task, message int64) error {
				return r.UpdateMessageMetadata(ctx, task, message, []byte("{}"))
			},
		}
		id := int64(0)
		for name, edit := range edits {
			for _, c := range []struct {
				status  string
				at      time.Time
				touched bool
			}{{"completed", ftOld, true}, {"rejected", ftOld, true}, {"ongoing", ftOld, false}, {"completed", recent, false}} {
				id++
				mustCreate(t, db, &model.Task{ID: id, UserID: delUser, WorkspaceID: delUser, Title: "t", Status: c.status, CreatedAt: ftOld.Local(), UpdatedAt: c.at.Local()})
				mustCreate(t, db, &model.Message{ID: 10 * id, TaskID: id, UserID: delUser, Sender: "agent", CreatedAt: ftOld.Local()})
				if err := edit(id, 10*id); err != nil {
					t.Fatal(name, err)
				}
				var got model.Task
				if err := db.Take(&got, id).Error; err != nil {
					t.Fatal(err)
				}
				if touched := !got.UpdatedAt.Equal(c.at); touched != c.touched {
					t.Errorf("%s of a %s task changed %v: touched %v", name, c.status, c.at, touched)
				}
			}
		}
		if got := finishedIDs(t, r, 0, 20); len(got) != 0 {
			t.Errorf("to be deleted: %v", got)
		}
	})
}

// An update that names no message of the task leaves the task as it is.
func TestAnEditOfNoMessageTouchesNothing(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		seedFinished(t, db)
		all := rowsByTable(t, db)
		// Message 20 is task 2's.
		for _, message := range []int64{999, 20} {
			if err := r.UpdateMessageMetadata(context.Background(), 1, message, []byte("{}")); err != nil {
				t.Fatal(err)
			}
		}
		if left := rowsByTable(t, db); !slices.Equal(left, all) {
			t.Error("an update of no message changed something")
		}
	})
}

// A task stays while others sit under it, as a former schedule's runs link its
// files, and goes a round after them. A schedule's own old runs go, a ring of
// parents comes apart, and a parent that is gone keeps nothing.
func TestAFinishedTaskWaitsForThoseUnderIt(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		ctx := context.Background()
		for _, task := range []struct {
			id, parent int64
			status     string
		}{
			{1, 0, "completed"}, {2, 1, "completed"}, // a former schedule and its run
			{3, 0, "completed"}, {4, 3, "notstarted"}, // a sub-task still to do
			{5, 0, "cron"}, {6, 5, "completed"}, {7, 5, "rejected"}, // a live schedule
			{8, 10, "completed"}, {9, 8, "completed"}, {10, 9, "completed"}, // a ring
			{11, 11, "completed"}, {12, 99, "completed"}, // its own parent, and a gone one
		} {
			mustCreate(t, db, &model.Task{ID: task.id, ParentID: task.parent, UserID: delUser, WorkspaceID: delUser, Title: "t", Status: task.status, CreatedAt: ftOld.Add(time.Duration(task.id) * -time.Second).Local(), UpdatedAt: ftOld.Local()})
		}
		for _, round := range [][]int64{{2, 6, 7, 10, 11, 12}, {1, 9}, {8}, {}} {
			if n, err := r.CountFinishedTasks(ctx, delUser, ftBefore, nil); err != nil || n != int64(len(round)) {
				t.Errorf("counted %d, %v, want those of %v", n, err, round)
			}
			listed := finishedIDs(t, r, 0, 20)
			if !slices.Equal(listed, round) {
				t.Errorf("listed %v, want %v", listed, round)
			}
			// Asked for each by name, only those listed go.
			for id := int64(1); id <= 12; id++ {
				if slices.Contains(listed, id) {
					continue
				}
				if _, err := r.DeleteFinishedTask(ctx, delUser, id, delUser, ftBefore, model.DocsStamp{}); !errors.Is(err, ErrNotFound) {
					t.Errorf("deleting task %d out of its round: %v", id, err)
				}
			}
			for _, id := range listed {
				if _, err := r.DeleteFinishedTask(ctx, delUser, id, delUser, ftBefore, model.DocsStamp{}); err != nil {
					t.Errorf("deleting task %d: %v", id, err)
				}
			}
		}
		var left []int64
		if err := db.Model(&model.Task{}).Order("id").Pluck("id", &left).Error; err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(left, []int64{3, 4, 5}) {
			t.Errorf("the tasks left are %v", left)
		}
	})
}

// An edit whose task cannot be written is not made.
func TestAnEditOfAMessageIsAllOrNothing(t *testing.T) {
	db, r := hooked(t, &hookRec{})
	ctx := context.Background()
	seedFinished(t, db)
	all := rowsByTable(t, db)
	if err := db.Callback().Update().Before("gorm:update").Register("fail_tasks", func(tx *gorm.DB) {
		if tx.Statement.Table == "tasks" {
			_ = tx.AddError(errHook)
		}
	}); err != nil {
		t.Fatal(err)
	}
	_, merged := r.MergeMessageMetadata(ctx, 1, 10, func(m map[string]any) error { m["a"] = 1; return nil })
	for name, err := range map[string]error{
		"MergeMessageMetadata":  merged,
		"UpdateMessageMetadata": r.UpdateMessageMetadata(ctx, 1, 10, []byte(`{"a":1}`)),
		"EditMessage":           r.EditMessage(ctx, 1, 10, func(model.Message) (string, []byte, error) { return "new", nil, nil }),
	} {
		if !errors.Is(err, errHook) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := db.Callback().Update().Before("gorm:update").Register("fail_messages", func(tx *gorm.DB) {
		if dest, _ := tx.Statement.Dest.(map[string]any); dest["metadata"] != nil && tx.Statement.Table == "messages" {
			_ = tx.AddError(errHook)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.EditMessage(ctx, 1, 10, func(model.Message) (string, []byte, error) { return "new", nil, nil }); !errors.Is(err, errHook) {
		t.Errorf("EditMessage, the message itself: %v", err)
	}
	if left := rowsByTable(t, db); !slices.Equal(left, all) {
		t.Error("an edit that failed changed something")
	}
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
		if _, err := r.DeleteFinishedTask(ctx, delUser, 1, delUser, ftBefore, model.DocsStamp{}); !errors.Is(err, errHook) {
			t.Errorf("%s refusing: %v", fail, err)
		}
	}
	rec.fail = ""
	for _, read := range []struct {
		table string
		nth   int
	}{{"tasks", 1}, {"messages", 1}, {"messages", 2}, {"tool_calls", 1}, {"tool_calls", 2}, {"task_plans", 1}, {"task_plans", 2}, {"workspaces", 1}, {"pano_doc_tasks", 1}, {"tasks", 2}, {"tasks", 3}, {"pano_docs", 1}, {"pano_comments", 1}} {
		name, reads := "fail_"+read.table, 0
		failing := func(tx *gorm.DB) {
			if tx.Statement.Table != read.table {
				return
			}
			if reads++; reads == read.nth {
				_ = tx.AddError(errHook)
			}
		}
		if err := db.Callback().Query().Before("gorm:query").Register(name, failing); err != nil {
			t.Fatal(err)
		}
		if _, err := r.DeleteFinishedTask(ctx, delUser, 1, delUser, ftBefore, model.DocsStamp{}); !errors.Is(err, errHook) {
			t.Errorf("%s not read, time %d: %v", read.table, read.nth, err)
		}
		if err := db.Callback().Query().Remove(name); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Callback().Update().Before("gorm:update").Register("fail_lock", func(tx *gorm.DB) { _ = tx.AddError(errHook) }); err != nil {
		t.Fatal(err)
	}
	if _, err := r.DeleteFinishedTask(ctx, delUser, 1, delUser, ftBefore, model.DocsStamp{}); !errors.Is(err, errHook) {
		t.Errorf("the lock refused: %v", err)
	}
	if err := db.Callback().Update().Remove("fail_lock"); err != nil {
		t.Fatal(err)
	}
	if left := rowsByTable(t, db); !slices.Equal(left, all) {
		t.Error("a deletion that failed changed something")
	}
	rec.took()
	if _, err := r.DeleteFinishedTask(ctx, delUser, 1, delUser, ftBefore, model.DocsStamp{}); err != nil {
		t.Fatal(err)
	}
	if got := rec.took(); got != "TaskDeleting [1] 1000; TasksDeleted [1]; after TaskDeleting; after TasksDeleted" {
		t.Errorf("deleting ran %q", got)
	}
}
