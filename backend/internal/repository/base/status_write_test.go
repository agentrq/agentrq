// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// statusTasks makes a workspace of its own with a task of each status.
func statusTasks(t *testing.T, db *gorm.DB, ws int64, statuses ...string) []model.Task {
	t.Helper()
	if err := db.AutoMigrate(&model.Workspace{}, &model.MergedWorkspace{}, &model.Task{}, &model.Message{}, &model.ToolCall{}, &model.TaskStateTransition{}, &model.TaskLatency{}); err != nil {
		t.Fatal(err)
	}
	tasks := make([]model.Task, len(statuses))
	for i, s := range statuses {
		tasks[i] = model.Task{ID: ws*100 + int64(i), WorkspaceID: ws, UserID: 7, Status: s, Assignee: "agent"}
	}
	if err := errors.Join(db.Create(&model.Workspace{ID: ws, UserID: 7}).Error, db.Create(&tasks).Error); err != nil {
		t.Fatal(err)
	}
	return tasks
}

func storedStatus(t *testing.T, db *gorm.DB, id int64) string {
	t.Helper()
	var m model.Task
	if err := db.Where("id = ?", id).Take(&m).Error; err != nil {
		t.Fatal(err)
	}
	return m.Status
}

// A write made from a status the task no longer has is refused whole: nothing
// is written, and no change of status is recorded.
func TestAStatusWriteFromAStaleStatusIsRefused(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		task := statusTasks(t, db, 1, "rejected")[0]
		task.Status, task.IfStatus = "ongoing", "notstarted"
		if _, err := r.UpdateTask(context.Background(), task, "Status"); !errors.Is(err, ErrVersionConflict) {
			t.Fatalf("got %v", err)
		}
		if got := storedStatus(t, db, task.ID); got != "rejected" {
			t.Errorf("stored %q", got)
		}
		if n := countRows(db, &model.TaskStateTransition{}, "task_id = ?", task.ID); n != 0 {
			t.Errorf("%d changes recorded", n)
		}
		task.IfStatus = "rejected"
		if got, err := r.UpdateTask(context.Background(), task, "Status"); err != nil || got.Status != "ongoing" {
			t.Errorf("from the status it has: %q, %v", got.Status, err)
		}
	})
}

// A task that is to be the only ongoing one of its workspace is refused while
// another is.
func TestAStatusWriteThatWantsToBeAlone(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		tasks := statusTasks(t, db, 1, "ongoing", "notstarted")
		statusTasks(t, db, 2, "notstarted")
		start := func(task model.Task) error {
			task.IfStatus, task.Status, task.IfNoneOngoing = task.Status, "ongoing", true
			_, err := r.UpdateTask(context.Background(), task, "Status")
			return err
		}
		if err := start(tasks[1]); !errors.Is(err, ErrOtherOngoing) {
			t.Errorf("beside an ongoing task: %v", err)
		}
		if err := start(tasks[0]); err != nil {
			t.Errorf("the ongoing task itself: %v", err)
		}
		if err := start(model.Task{ID: 200, WorkspaceID: 2, UserID: 7, Status: "notstarted"}); err != nil {
			t.Errorf("another workspace's ongoing task counts for nothing: %v", err)
		}
		moved := model.Task{ID: 200, WorkspaceID: 1, UserID: 7, Status: "ongoing"}
		if err := start(moved); !errors.Is(err, ErrVersionConflict) {
			t.Errorf("a task moved since it was read: %v", err)
		}
		gone := model.Task{ID: 300, WorkspaceID: 3, UserID: 7, Status: "notstarted"}
		if err := start(gone); !errors.Is(err, ErrNotFound) {
			t.Errorf("a workspace that is gone: %v", err)
		}
	})
}

// Two tasks started at the same moment: one of them is, whichever comes first.
func TestOnlyOneOfTwoStartsAtOnceIsTaken(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		for round := range int64(25) {
			tasks := statusTasks(t, db, round+1, "notstarted", "notstarted")
			var wg sync.WaitGroup
			errs := make([]error, len(tasks))
			for i, task := range tasks {
				wg.Go(func() {
					task.IfStatus, task.Status, task.IfNoneOngoing = "notstarted", "ongoing", true
					_, errs[i] = r.UpdateTask(context.Background(), task, "Status")
				})
			}
			wg.Wait()
			taken := 0
			for _, err := range errs {
				switch {
				case err == nil:
					taken++
				case !errors.Is(err, ErrOtherOngoing):
					t.Fatalf("round %d: %v", round, err)
				}
			}
			if taken != 1 {
				t.Fatalf("round %d: %d taken", round, taken)
			}
		}
	})
}

// Where the other ongoing tasks cannot be looked for, nothing is written.
func TestAStatusWriteThatCannotLookForOthers(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		task := statusTasks(t, db, 1, "notstarted")[0]
		down := errors.New("database unavailable")
		if err := db.Callback().Query().Before("gorm:query").Register("test:others", func(tx *gorm.DB) {
			if _, ok := tx.Statement.Dest.(*[]int64); ok {
				_ = tx.AddError(down)
			}
		}); err != nil {
			t.Fatal(err)
		}
		task.IfStatus, task.Status, task.IfNoneOngoing = "notstarted", "ongoing", true
		if _, err := r.UpdateTask(context.Background(), task, "Status"); !errors.Is(err, down) {
			t.Fatalf("got %v", err)
		}
		if got := storedStatus(t, db, task.ID); got != "notstarted" {
			t.Errorf("stored %q", got)
		}
	})
}

// Whatever else takes a workspace and its tasks takes them in the order a
// start does, the workspace first, so neither is lost to a deadlock.
func TestBesideAStart(t *testing.T) {
	for name, other := range map[string]func(r Repository, task model.Task) error{
		"a message's field is emptied": func(r Repository, task model.Task) error {
			return r.EmptyMessageField(context.Background(), task.WorkspaceID, task.ID, 7, 1, "deniedCommand")
		},
		"the workspace is deleted": func(r Repository, task model.Task) error {
			_, err := r.DeleteWorkspace(context.Background(), task.WorkspaceID, 7)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
				if db.Name() != "postgres" {
					t.Skip("SQLite has one writer at a time")
				}
				if err := db.AutoMigrate(model.Migrated()...); err != nil {
					t.Fatal(err)
				}
				task := statusTasks(t, db, 1, "notstarted")[0]
				if err := db.Create(&model.Message{ID: 1, TaskID: task.ID, Metadata: []byte(`{"deniedCommand":"rm"}`)}).Error; err != nil {
					t.Fatal(err)
				}
				done := make(chan error, 1)
				err := db.Transaction(func(tx *gorm.DB) error {
					// What a start holds first.
					if err := holdWorkspace(tx, 1, 7); err != nil {
						return err
					}
					go func() { done <- other(r, task) }()
					for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
						var waiting int64
						if err := db.Raw("SELECT COUNT(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'").Scan(&waiting).Error; err != nil {
							return err
						}
						if waiting > 0 {
							break
						}
						if time.Now().After(end) {
							return errors.New("nothing waits for the workspace")
						}
					}
					var held model.Task
					return tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", task.ID).Take(&held).Error
				})
				if err != nil {
					t.Errorf("the start: %v", err)
				}
				if err := <-done; err != nil {
					t.Errorf("the other: %v", err)
				}
			})
		})
	}
}
