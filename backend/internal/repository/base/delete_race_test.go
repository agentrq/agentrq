// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"gorm.io/datatypes"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

type pauseKey struct{}

// pause holds a transaction open after its first write of kind to table.
type pause struct {
	kind, table   string
	held, release chan struct{}
	done          bool
}

// pauses has db hold the transaction of a context made by paused.
func pauses(t *testing.T, db *gorm.DB) {
	t.Helper()
	hold := func(kind string) func(*gorm.DB) {
		return func(tx *gorm.DB) {
			p, _ := tx.Statement.Context.Value(pauseKey{}).(*pause)
			if p == nil || p.done || p.kind != kind || tx.Statement.Table != p.table {
				return
			}
			p.done = true
			close(p.held)
			<-p.release
		}
	}
	if err := errors.Join(
		db.Callback().Create().After("gorm:create").Register("test:pause", hold("create")),
		db.Callback().Delete().After("gorm:delete").Register("test:pause", hold("delete")),
	); err != nil {
		t.Fatal(err)
	}
}

func paused(kind, table string) (context.Context, *pause) {
	p := &pause{kind: kind, table: table, held: make(chan struct{}), release: make(chan struct{})}
	return context.WithValue(context.Background(), pauseKey{}, p), p
}

// inTurn runs first up to its pause, then second, which must wait for it, and
// lets both finish.
func inTurn(t *testing.T, p *pause, first, second func()) {
	t.Helper()
	one, two := make(chan struct{}), make(chan struct{})
	go func() { defer close(one); first() }()
	select {
	case <-p.held:
	case <-one:
		t.Fatal("the first never paused")
	}
	go func() { defer close(two); second() }()
	select {
	case <-two:
		t.Error("the second did not wait for the first")
	case <-time.After(300 * time.Millisecond):
	}
	close(p.release)
	<-one
	<-two
}

const (
	raceUser     = int64(10)
	raceWS       = int64(1)
	raceSchedule = int64(5)
	raceRun      = int64(6)
)

var raceFile = datatypes.JSON(`[{"id":"f","url":"x"}]`)

func raceSeed(t *testing.T, db *gorm.DB) model.Task {
	t.Helper()
	migrateAll(t, db)
	pauses(t, db)
	mustCreate(t, db,
		&model.Workspace{ID: raceWS, UserID: raceUser, Name: "w"},
		&model.Task{ID: raceSchedule, WorkspaceID: raceWS, UserID: raceUser, Status: "cron", CronSchedule: "0 9 * * *", Attachments: raceFile},
	)
	return model.Task{ID: raceRun, ParentID: raceSchedule, WorkspaceID: raceWS, UserID: raceUser, Status: "notstarted", Attachments: raceFile, CreatedAt: dbT0}
}

// A schedule's deletion waits for a run being made from it, which then keeps
// the schedule's files named.
func TestRunStartAndScheduleDeletion_TheRunFirst(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		run := raceSeed(t, db)
		ctx, p := paused("create", "task_state_transitions")
		inTurn(t, p, func() {
			if created, err := r.SystemCreateCronRun(ctx, run); !created || err != nil {
				t.Errorf("run: %v, %v", created, err)
			}
		}, func() {
			if _, err := r.DeleteTask(context.Background(), raceWS, raceSchedule, raceUser); err != nil {
				t.Errorf("delete: %v", err)
			}
		})
		keepers, err := r.ListRunFiles(context.Background(), raceUser, []int64{raceSchedule})
		if err != nil || len(keepers) != 1 || keepers[0].TaskID != raceRun || keepers[0].ParentID != raceSchedule || keepers[0].ID != "f" {
			t.Errorf("what names the schedule's files: %+v, %v", keepers, err)
		}
	})
}

// A run that starts behind its schedule's deletion, or behind its
// workspace's, is not made.
func TestRunStartAndScheduleDeletion_TheDeletionFirst(t *testing.T) {
	for name, remove := range map[string]func(context.Context, Repository) error{
		"the schedule": func(ctx context.Context, r Repository) error {
			_, err := r.DeleteTask(ctx, raceWS, raceSchedule, raceUser)
			return err
		},
		"the workspace": func(ctx context.Context, r Repository) error {
			_, err := r.DeleteWorkspace(ctx, raceWS, raceUser)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
				run := raceSeed(t, db)
				ctx, p := paused("delete", "tasks")
				inTurn(t, p, func() {
					if err := remove(ctx, r); err != nil {
						t.Errorf("delete: %v", err)
					}
				}, func() {
					if created, err := r.SystemCreateCronRun(context.Background(), run); created || err != nil {
						t.Errorf("run: %v, %v", created, err)
					}
				})
				if n := countRows(db, &model.Task{}, "1 = 1") + countRows(db, &model.TaskStateTransition{}, "task_id = ?", raceRun); n != 0 {
					t.Errorf("%d rows left of the run", n)
				}
			})
		})
	}
}

// A workspace's deletion waits for a run being made in it and takes it too,
// with what it names.
func TestRunStartAndWorkspaceDeletion_TheRunFirst(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		run := raceSeed(t, db)
		ctx, p := paused("create", "task_state_transitions")
		var files []model.TaskAttachment
		inTurn(t, p, func() {
			if created, err := r.SystemCreateCronRun(ctx, run); !created || err != nil {
				t.Errorf("run: %v, %v", created, err)
			}
		}, func() {
			var err error
			if files, err = r.DeleteWorkspace(context.Background(), raceWS, raceUser); err != nil {
				t.Errorf("delete: %v", err)
			}
		})
		if n := countRows(db, &model.Task{}, "1 = 1") + countRows(db, &model.TaskStateTransition{}, "1 = 1"); n != 0 {
			t.Errorf("%d rows left", n)
		}
		var named []int64
		for _, f := range files {
			named = append(named, f.TaskID)
		}
		slices.Sort(named)
		if !slices.Equal(named, []int64{raceSchedule, raceRun}) {
			t.Errorf("files of tasks %v", named)
		}
	})
}

// A run made while a workspace's tasks were being deleted goes with them, or,
// when it cannot, nothing does.
func TestDeleteWorkspace_TakesALateRun(t *testing.T) {
	for name, breaks := range map[string]string{"goes": "", "its messages stay": "messages", "its calls stay": "tool_calls", "its plan stays": "task_plans", "its links stay": "task_blockers",
		"its history stays": "task_state_transitions", "a hook refuses": "hook", "it stays": "tasks"} {
		t.Run(name, func(t *testing.T) {
			forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
				run := raceSeed(t, db)
				// The run is written just after the delete that should have
				// taken it, and then breaks what takes it.
				deletes := map[string]int{}
				hooked := 0
				err := db.Callback().Delete().After("gorm:delete").Register("test:late", func(tx *gorm.DB) {
					table := tx.Statement.Table
					deletes[table]++
					if table == "tasks" && deletes[table] == 1 {
						// A task made with messages, as a fork of one is, may
						// be among the late ones.
						for _, row := range []any{&run, &model.Message{ID: 1, TaskID: run.ID, UserID: raceUser, Attachments: raceFile}, &model.ToolCall{ID: 1, TaskID: run.ID, WorkspaceID: raceWS}, &model.TaskBlocker{TaskID: run.ID, BlockerID: raceSchedule, UserID: raceUser}} {
							if err := tx.Session(&gorm.Session{NewDB: true}).Create(row).Error; err != nil {
								_ = tx.AddError(err)
							}
						}
					}
				})
				if err == nil {
					err = db.Callback().Delete().Before("gorm:delete").Register("test:break", func(tx *gorm.DB) {
						if tx.Statement.Table == breaks && deletes[breaks] == 1 {
							_ = tx.AddError(errInjected)
						}
					})
				}
				if err != nil {
					t.Fatal(err)
				}
				SetHooks([]addon.Hooks{{TasksDeleted: func(*gorm.DB, any) error {
					if hooked++; hooked == 2 && breaks == "hook" {
						return errInjected
					}
					return nil
				}}})
				t.Cleanup(func() { SetHooks(nil) })

				files, err := r.DeleteWorkspace(context.Background(), raceWS, raceUser)
				left := countRows(db, &model.Task{}, "1 = 1")
				switch {
				case breaks == "" && (err != nil || left+countRows(db, &model.Message{}, "1 = 1")+countRows(db, &model.ToolCall{}, "1 = 1")+countRows(db, &model.TaskBlocker{}, "1 = 1") != 0 || len(files) != 3):
					t.Errorf("%v, %d tasks left, files %+v", err, left, files)
				case breaks != "" && (!errors.Is(err, errInjected) || left != 1):
					t.Errorf("%v, %d tasks left, want the failure and the schedule alone", err, left)
				}
			})
		})
	}
}

// What names a file is read in batches, a workspace's tasks being more than a
// statement may bind; messages name files too, and only the account's own
// tasks are read.
func TestWhoNamesAFile(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		run := raceSeed(t, db)
		last := int64(fileNamerBatch + 100)
		stranded := func(id, parent, user int64) *model.Task {
			return &model.Task{ID: id, ParentID: parent, WorkspaceID: raceWS, UserID: user, Attachments: raceFile}
		}
		mustCreate(t, db, &run,
			&model.Task{ID: last, WorkspaceID: raceWS, UserID: raceUser},
			&model.Task{ID: last + 1, WorkspaceID: raceWS, UserID: raceUser, Attachments: raceFile},
			stranded(last+2, raceSchedule, raceUser+1),
			stranded(last+3, 9999, raceUser),
			stranded(last+4, 9999, raceUser+1),
			&model.Message{ID: 1, TaskID: last, UserID: raceUser, Attachments: raceFile},
			&model.Message{ID: 2, TaskID: raceRun, UserID: raceUser, Attachments: raceFile},
			&model.Message{ID: 3, TaskID: raceRun, UserID: raceUser},
			&model.Message{ID: 4, TaskID: last + 2, UserID: raceUser + 1, Attachments: raceFile},
		)
		ids := []int64{raceSchedule}
		for id := int64(100); id <= last+4; id++ {
			ids = append(ids, id)
		}
		ctx := context.Background()
		reads := map[string]struct {
			read func() ([]model.TaskAttachment, error)
			want []model.TaskAttachment
		}{
			"tasks": {func() ([]model.TaskAttachment, error) { return r.ListTaskFiles(ctx, raceUser, ids) },
				[]model.TaskAttachment{{TaskID: raceSchedule}, {TaskID: last}, {TaskID: last + 1}, {TaskID: last + 3, ParentID: 9999}}},
			"runs": {func() ([]model.TaskAttachment, error) { return r.ListRunFiles(ctx, raceUser, ids) },
				[]model.TaskAttachment{{TaskID: raceRun, ParentID: raceSchedule}, {TaskID: raceRun, ParentID: raceSchedule}}},
			"stranded": {func() ([]model.TaskAttachment, error) { return r.ListStrandedRunFiles(ctx, raceUser) },
				[]model.TaskAttachment{{TaskID: last + 3, ParentID: 9999}}},
			"account": {func() ([]model.TaskAttachment, error) { return r.ListAccountFiles(ctx, raceUser) },
				[]model.TaskAttachment{{TaskID: raceSchedule}, {TaskID: raceRun, ParentID: raceSchedule}, {TaskID: raceRun, ParentID: raceSchedule},
					{TaskID: last}, {TaskID: last + 1}, {TaskID: last + 3, ParentID: 9999}}},
		}
		for name, rd := range reads {
			got, err := rd.read()
			slices.SortFunc(got, func(a, b model.TaskAttachment) int { return int(a.TaskID - b.TaskID) })
			for i := range rd.want {
				rd.want[i].ID, rd.want[i].URL = "f", "x"
			}
			if err != nil || !slices.Equal(got, rd.want) {
				t.Errorf("%s: %+v, %v, want %+v", name, got, err, rd.want)
			}
		}
		for _, table := range []string{"messages", "tasks"} {
			failOn(t, db, "query", table)
			for name, rd := range reads {
				if name == "stranded" && table == "messages" {
					continue // it reads none
				}
				if _, err := rd.read(); !errors.Is(err, errInjected) {
					t.Errorf("%s with %s unread: err = %v", name, table, err)
				}
			}
		}
	})
}

// A message written behind its task's deletion is refused: by the foreign key
// on Postgres, by a trigger on SQLite, which comes off for a migration.
func TestAMessageBehindItsTasksDeletionIsRefused(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		raceSeed(t, db)
		ctx := context.Background()
		guard := func() {
			t.Helper()
			for range 2 {
				if err := RefuseOrphanMessages(db); err != nil {
					t.Fatal(err)
				}
			}
		}
		guard()
		if db.Name() == "sqlite" {
			// SQLite refuses to rebuild a table a trigger names.
			if err := db.Migrator().AlterColumn(&model.Task{}, "Title"); err == nil {
				t.Error("the tasks table was rebuilt with the guard on")
			}
		}
		if err := AllowOrphanMessages(db); err != nil {
			t.Fatal(err)
		}
		if err := db.Migrator().AlterColumn(&model.Task{}, "Title"); err != nil {
			t.Fatalf("rebuild: %v", err)
		}
		guard()

		if err := r.CreateMessage(ctx, model.Message{ID: 1, TaskID: raceSchedule, UserID: raceUser, Sender: "human"}); err != nil {
			t.Fatalf("a task's message: %v", err)
		}
		if _, err := r.DeleteTask(ctx, raceWS, raceSchedule, raceUser); err != nil {
			t.Fatal(err)
		}
		err := r.CreateMessage(ctx, model.Message{ID: 2, TaskID: raceSchedule, UserID: raceUser, Sender: "human"})
		if err == nil || countRows(db, &model.Message{}, "1 = 1") != 0 {
			t.Errorf("a message of a deleted task: %v", err)
		}
	})
}
