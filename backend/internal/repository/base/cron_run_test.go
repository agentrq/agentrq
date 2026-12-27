// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func cronRunRepo(t *testing.T, tables ...any) (*gorm.DB, Repository) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	if err := db.AutoMigrate(tables...); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db, New(&mockDB{db: db})
}

// failHistoryWrites makes every insert into the status history fail, as a
// database that refuses the write would.
func failHistoryWrites(t *testing.T, db *gorm.DB) {
	t.Helper()
	err := db.Callback().Create().Before("gorm:create").Register("test:fail_history", func(tx *gorm.DB) {
		if tx.Statement.Table == "task_state_transitions" {
			_ = tx.AddError(errors.New("database unavailable"))
		}
	})
	if err != nil {
		t.Fatalf("register callback: %v", err)
	}
}

var cronRunAt = time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)

func TestSystemCreateCronRun(t *testing.T) {
	ctx := context.Background()
	run := func(id int64) model.Task {
		return model.Task{ID: id, CreatedAt: cronRunAt, UserID: 1, WorkspaceID: 10, ParentID: 5, Status: "notstarted"}
	}

	// scheduled is a database holding the schedule the runs are of.
	scheduled := func(t *testing.T) (*gorm.DB, Repository) {
		t.Helper()
		db, repo := cronRunRepo(t, &model.Task{}, &model.TaskStateTransition{}, &model.TaskLatency{})
		mustCreate(t, db, &model.Task{ID: 5, UserID: 1, WorkspaceID: 10, Status: "cron"})
		return db, repo
	}

	t.Run("OneRunPerMinute", func(t *testing.T) {
		db, repo := scheduled(t)
		created, err := repo.SystemCreateCronRun(ctx, run(1))
		if err != nil || !created {
			t.Fatalf("expected the first run created, got %v, %v", created, err)
		}
		created, err = repo.SystemCreateCronRun(ctx, run(2))
		if err != nil || created {
			t.Fatalf("expected the second run of the minute skipped quietly, got %v, %v", created, err)
		}
		var history int64
		db.Model(&model.TaskStateTransition{}).Count(&history)
		if history != 1 {
			t.Errorf("expected history for the created run only, got %d rows", history)
		}
	})

	t.Run("DatabaseUnavailable", func(t *testing.T) {
		_, repo := cronRunRepo(t)
		if created, err := repo.SystemCreateCronRun(ctx, run(1)); err == nil || created {
			t.Fatalf("expected an error with no tasks table, got %v, %v", created, err)
		}
	})

	t.Run("NoScheduleNoRun", func(t *testing.T) {
		db, repo := scheduled(t)
		// A schedule turned into a task since, and one that is gone.
		if err := db.Model(&model.Task{}).Where("id = 5").Update("status", "notstarted").Error; err != nil {
			t.Fatal(err)
		}
		for i, parent := range []int64{5, 6} {
			late := run(int64(i + 1))
			late.ParentID = parent
			late.CreatedAt = cronRunAt.Add(time.Duration(i) * time.Minute)
			if created, err := repo.SystemCreateCronRun(ctx, late); err != nil || created {
				t.Errorf("parent %d: got %v, %v, want no run and no error", parent, created, err)
			}
		}
		var tasks, history int64
		db.Model(&model.Task{}).Count(&tasks)
		db.Model(&model.TaskStateTransition{}).Count(&history)
		if tasks != 1 || history != 0 {
			t.Errorf("%d tasks and %d rows of history, want the schedule alone", tasks, history)
		}
	})

	t.Run("ScheduleUnread", func(t *testing.T) {
		db, repo := scheduled(t)
		failOn(t, db, "query", "tasks")
		if created, err := repo.SystemCreateCronRun(ctx, run(1)); !errors.Is(err, errInjected) || created {
			t.Errorf("got %v, %v, want the read's failure", created, err)
		}
	})

	t.Run("HistoryWriteFails", func(t *testing.T) {
		db, repo := scheduled(t)
		failHistoryWrites(t, db)
		if created, err := repo.SystemCreateCronRun(ctx, run(1)); err == nil || created {
			t.Fatalf("expected the history failure returned, got %v, %v", created, err)
		}
		var tasks int64
		db.Model(&model.Task{}).Count(&tasks)
		if tasks != 1 {
			t.Errorf("expected the run rolled back with its history, got %d tasks", tasks)
		}
	})
}

func TestSystemStartOneTimeTask(t *testing.T) {
	ctx := context.Background()
	seed := func(t *testing.T, repo Repository) model.Task {
		t.Helper()
		tmpl, err := repo.CreateTask(ctx, model.Task{ID: 1, UserID: 1, WorkspaceID: 10, Status: "cron", CronSchedule: "0 9 1 1 *", Body: "once"})
		if err != nil {
			t.Fatalf("seed: %v", err)
		}
		tmpl.Body = "once, now"
		tmpl.CreatedAt = cronRunAt
		tmpl.UpdatedAt = cronRunAt.Add(time.Second)
		return tmpl
	}

	t.Run("StartsOnce", func(t *testing.T) {
		db, repo := cronRunRepo(t, &model.Task{}, &model.TaskStateTransition{}, &model.TaskLatency{})
		tmpl := seed(t, repo)
		started, err := repo.SystemStartOneTimeTask(ctx, tmpl)
		if err != nil || !started {
			t.Fatalf("expected the template started, got %v, %v", started, err)
		}
		started, err = repo.SystemStartOneTimeTask(ctx, tmpl)
		if err != nil || started {
			t.Fatalf("expected a second start to change nothing, got %v, %v", started, err)
		}

		var got model.Task
		db.First(&got, 1)
		if got.Status != "notstarted" || got.CronSchedule != "" || got.Body != "once, now" || !got.CreatedAt.Equal(cronRunAt) {
			t.Errorf("unexpected task after start: %+v", got)
		}
		history, _ := repo.ListTaskStateTransitions(ctx, 1)
		if len(history) != 2 || history[1].ToState != model.TaskStateFromStatus("notstarted") {
			t.Errorf("expected cron then notstarted in the history, got %+v", history)
		}
	})

	t.Run("DatabaseUnavailable", func(t *testing.T) {
		_, repo := cronRunRepo(t)
		if started, err := repo.SystemStartOneTimeTask(ctx, model.Task{ID: 1}); err == nil || started {
			t.Fatalf("expected an error with no tasks table, got %v, %v", started, err)
		}
	})

	t.Run("HistoryReadFails", func(t *testing.T) {
		db, repo := cronRunRepo(t, &model.Task{})
		if err := db.Create(&model.Task{ID: 1, Status: "cron"}).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
		if started, err := repo.SystemStartOneTimeTask(ctx, model.Task{ID: 1}); err == nil || started {
			t.Fatalf("expected an error with no history table, got %v, %v", started, err)
		}
	})

	t.Run("HistoryWriteFails", func(t *testing.T) {
		db, repo := cronRunRepo(t, &model.Task{}, &model.TaskStateTransition{}, &model.TaskLatency{})
		tmpl := seed(t, repo)
		failHistoryWrites(t, db)
		if started, err := repo.SystemStartOneTimeTask(ctx, tmpl); err == nil || started {
			t.Fatalf("expected the history failure returned, got %v, %v", started, err)
		}
		var got model.Task
		db.First(&got, 1)
		if got.Status != "cron" {
			t.Errorf("expected the start rolled back, got status %q", got.Status)
		}
	})
}
