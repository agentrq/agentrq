// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/dataerr"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

const tbWorkspace, tbUser = int64(100), int64(1)

func blockerTables(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := db.AutoMigrate(&model.Task{}, &model.Message{}, &model.ToolCall{}, &model.TaskStateTransition{}, &model.TaskBlocker{}); err != nil {
		t.Fatal(err)
	}
}

func blockerTask(t *testing.T, db *gorm.DB, id int64, status string) {
	t.Helper()
	if err := db.Create(&model.Task{ID: id, WorkspaceID: tbWorkspace, UserID: tbUser, Status: status, Assignee: "agent", Title: fmt.Sprintf("task %d", id), SortOrder: float64(id)}).Error; err != nil {
		t.Fatal(err)
	}
}

func setTaskStatus(t *testing.T, db *gorm.DB, id int64, status string) {
	t.Helper()
	if err := db.Model(&model.Task{}).Where("id = ?", id).Update("status", status).Error; err != nil {
		t.Fatal(err)
	}
}

// link writes each pair, a task and what it waits on, unchecked.
func link(t *testing.T, db *gorm.DB, pairs ...[2]int64) {
	t.Helper()
	for _, p := range pairs {
		if err := addTaskBlockers(db, tbUser, p[0], []int64{p[1]}, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
}

// blockersOf are the ids task waits on, in order.
func blockersOf(t *testing.T, db *gorm.DB, task int64) []int64 {
	t.Helper()
	ids := []int64{}
	if err := db.Model(&model.TaskBlocker{}).Where("task_id = ?", task).Order("blocker_id").Pluck("blocker_id", &ids).Error; err != nil {
		t.Fatal(err)
	}
	return ids
}

func notStarted(id int64) model.Task {
	return model.Task{ID: id, WorkspaceID: tbWorkspace, UserID: tbUser, IfStatus: "notstarted"}
}

func TestATaskIsHeldUntilEveryBlockerIsCompleted(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		blockerTables(t, db)
		blockerTask(t, db, 1, "ongoing")
		blockerTask(t, db, 2, "notstarted")
		if _, err := r.CreateTask(ctx, model.Task{ID: 3, WorkspaceID: tbWorkspace, UserID: tbUser, Status: "notstarted", Assignee: "agent", SortOrder: 3, BlockerTaskIDs: []int64{1, 2}}); err != nil {
			t.Fatal(err)
		}
		for _, step := range []struct {
			id     int64
			status string
			next   int64 // what GetNextTask hands out, 0 for nothing
			open   int   // how many tasks 3 still waits on
		}{
			{1, "completed", 2, 1},
			{2, "completed", 3, 0},
			{1, "ongoing", 0, 1},
			{1, "rejected", 0, 1},
			{1, "paused", 0, 1},
		} {
			setTaskStatus(t, db, step.id, step.status)
			got, err := r.GetNextTask(ctx, tbWorkspace, tbUser, []int64{0})
			if err != nil && !errors.Is(err, ErrNotFound) {
				t.Fatal(err)
			}
			if got.ID != step.next {
				t.Errorf("task %d %s: next is %d, want %d", step.id, step.status, got.ID, step.next)
			}
			open, err := r.CountOpenBlockers(ctx, []int64{1, 2, 3})
			if err != nil {
				t.Fatal(err)
			}
			if open[3] != step.open || open[1] != 0 || open[2] != 0 {
				t.Errorf("task %d %s: open blockers %v, want %d on task 3 alone", step.id, step.status, open, step.open)
			}
		}
		// A link whose blocker is gone holds nothing.
		if err := db.Delete(&model.Task{}, "id = ?", 1).Error; err != nil {
			t.Fatal(err)
		}
		if got, err := r.GetNextTask(ctx, tbWorkspace, tbUser, []int64{0}); err != nil || got.ID != 3 {
			t.Errorf("with its blocker gone: next is %d, %v; want 3", got.ID, err)
		}
	})
}

func TestCountOpenBlockersOfNoTasks(t *testing.T) {
	forEachDB(t, func(t *testing.T, _ *gorm.DB, r Repository) {
		if open, err := r.CountOpenBlockers(context.Background(), nil); err != nil || len(open) != 0 {
			t.Errorf("got %v, %v; want none", open, err)
		}
	})
}

// A list is cut at its limit, so held tasks must be left out by the query:
// dropped afterwards, enough of them hide the ready one behind them.
func TestHeldTasksHideNoReadyOne(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		blockerTables(t, db)
		blockerTask(t, db, 1, "ongoing")
		for id := int64(2); id <= 101; id++ {
			blockerTask(t, db, id, "notstarted")
			link(t, db, [2]int64{id, 1})
		}
		blockerTask(t, db, 102, "notstarted")
		f := TaskFilter{WorkspaceID: tbWorkspace, Status: []string{"notstarted"}, Limit: 100}
		all, err := r.ListTasks(context.Background(), f, tbUser)
		if err != nil || len(all) != 100 {
			t.Fatalf("without Ready: %d tasks, %v; want 100", len(all), err)
		}
		f.Ready = true
		ready, err := r.ListTasks(context.Background(), f, tbUser)
		if err != nil || len(ready) != 1 || ready[0].ID != 102 {
			t.Errorf("ready: %d tasks, %v; want 102 alone", len(ready), err)
		}
	})
}

func TestALoopIsRefusedNamingItsTasks(t *testing.T) {
	for _, tc := range []struct {
		name  string
		links [][2]int64
		add   int64
		path  []int64
	}{
		{"itself", nil, 1, []int64{1, 1}},
		{"two tasks", [][2]int64{{2, 1}}, 2, []int64{1, 2, 1}},
		{"four, by the shortest way", [][2]int64{{2, 3}, {3, 4}, {4, 1}, {2, 5}, {5, 6}, {6, 3}}, 2, []int64{1, 2, 3, 4, 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
				blockerTables(t, db)
				for id := int64(1); id <= 7; id++ {
					blockerTask(t, db, id, "notstarted")
				}
				link(t, db, tc.links...)
				link(t, db, [2]int64{1, 7})
				err := r.ChangeTaskBlockers(context.Background(), notStarted(1), []int64{tc.add}, []int64{7}, 20)
				var loop *dataerr.BlockerLoop
				if !errors.As(err, &loop) || !slices.Equal(loop.Path, tc.path) {
					t.Fatalf("got %v (%+v), want the loop %v", err, loop, tc.path)
				}
				if loop.Error() == "" {
					t.Error("the loop has no message")
				}
				if got := blockersOf(t, db, 1); !slices.Equal(got, []int64{7}) {
					t.Errorf("task 1 waits on %v, want it unchanged", got)
				}
			})
		})
	}
}

func TestChangeTaskBlockers(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		blockerTables(t, db)
		for id := int64(1); id <= 5; id++ {
			blockerTask(t, db, id, "notstarted")
		}
		link(t, db, [2]int64{2, 5})
		change := func(add, remove []int64, want ...int64) {
			t.Helper()
			if err := r.ChangeTaskBlockers(ctx, notStarted(1), add, remove, 2); err != nil {
				t.Fatal(err)
			}
			if got := blockersOf(t, db, 1); !slices.Equal(got, want) {
				t.Errorf("task 1 waits on %v, want %v", got, want)
			}
		}
		change([]int64{2}, nil, 2)
		change([]int64{3}, nil, 2, 3) // another edit's link stays
		change([]int64{3}, []int64{4}, 2, 3)
		change([]int64{4}, []int64{2}, 3, 4)

		if err := r.ChangeTaskBlockers(ctx, notStarted(1), []int64{5}, nil, 2); !errors.Is(err, dataerr.ErrTooManyBlockers) {
			t.Errorf("a third of two: %v, want ErrTooManyBlockers", err)
		}
		other := notStarted(1)
		other.WorkspaceID = 999
		if err := r.ChangeTaskBlockers(ctx, other, []int64{5}, nil, 20); !errors.Is(err, ErrNotFound) {
			t.Errorf("a task of another workspace: %v, want ErrNotFound", err)
		}
		setTaskStatus(t, db, 1, "ongoing")
		if err := r.ChangeTaskBlockers(ctx, notStarted(1), nil, []int64{3}, 20); !errors.Is(err, ErrVersionConflict) {
			t.Errorf("a task started meanwhile: %v, want ErrVersionConflict", err)
		}
		if got := blockersOf(t, db, 1); !slices.Equal(got, []int64{3, 4}) {
			t.Errorf("after the refused changes task 1 waits on %v, want 3 and 4", got)
		}
		if got := blockersOf(t, db, 2); !slices.Equal(got, []int64{5}) {
			t.Errorf("task 2 waits on %v, want its own link left alone", got)
		}
	})
}

// Two changes at once, each fine alone, would close a loop together: the
// second waits for the first and is refused.
func TestTwoChangesAtOnceCloseNoLoop(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		if db.Name() != "postgres" {
			t.Skip("SQLite has one writer")
		}
		blockerTables(t, db)
		blockerTask(t, db, 1, "notstarted")
		blockerTask(t, db, 2, "notstarted")
		second := make(chan error, 1)
		err := db.Transaction(func(tx *gorm.DB) error {
			if err := lockBlockers(tx, tbUser); err != nil {
				return err
			}
			go func() {
				second <- r.ChangeTaskBlockers(context.Background(), notStarted(2), []int64{1}, nil, 20)
			}()
			for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
				var n int64
				if err := db.Raw("SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND NOT granted AND classid = ? "+
					"AND database = (SELECT oid FROM pg_database WHERE datname = current_database())", blockersLockClass).Scan(&n).Error; err != nil {
					return err
				}
				if n == 1 {
					break
				}
				if time.Now().After(deadline) {
					t.Error("the second change never waited")
					break
				}
			}
			return addTaskBlockers(tx, tbUser, 1, []int64{2}, time.Now())
		})
		if err != nil {
			t.Fatal(err)
		}
		var loop *dataerr.BlockerLoop
		if err := <-second; !errors.As(err, &loop) {
			t.Errorf("the second change: %v, want a loop", err)
		}
	})
}

func TestListTaskBlockersAndWaitingTasks(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		blockerTables(t, db)
		for id, status := range []string{"completed", "ongoing", "notstarted", "notstarted", "completed", "rejected"} {
			blockerTask(t, db, int64(id+1), status)
		}
		link(t, db, [2]int64{3, 1}, [2]int64{3, 2}, [2]int64{4, 3}, [2]int64{5, 3}, [2]int64{6, 3})
		ids := func(ts []model.Task) []int64 {
			out := []int64{}
			for _, m := range ts {
				out = append(out, m.ID)
			}
			slices.Sort(out)
			return out
		}
		blockedBy, blocks, err := r.ListTaskBlockers(ctx, tbUser, 3)
		if err != nil || !slices.Equal(ids(blockedBy), []int64{1, 2}) || !slices.Equal(ids(blocks), []int64{4, 5, 6}) {
			t.Fatalf("blocked by %v, blocks %v, %v", ids(blockedBy), ids(blocks), err)
		}
		if b := blockedBy[0]; b.Title != "task 1" || b.Status != "completed" || b.WorkspaceID != tbWorkspace {
			t.Errorf("the first blocker reads %+v", b)
		}
		if a, b, err := r.ListTaskBlockers(ctx, tbUser+1, 3); err != nil || len(a)+len(b) != 0 {
			t.Errorf("another account's read: %v, %v, %v; want nothing", a, b, err)
		}
		if waiting, err := r.ListWaitingTasks(ctx, 3); err != nil || !slices.Equal(ids(waiting), []int64{4}) {
			t.Errorf("waiting on 3: %v, %v; want the unfinished 4 alone", ids(waiting), err)
		}
		if rows, err := r.ListTaskRows(ctx, tbUser, []int64{1, 2, 99}); err != nil || !slices.Equal(ids(rows), []int64{1, 2}) {
			t.Errorf("rows: %v, %v; want 1 and 2", ids(rows), err)
		}
		if rows, err := r.ListTaskRows(ctx, tbUser+1, []int64{1}); err != nil || len(rows) != 0 {
			t.Errorf("another account's rows: %v, %v; want none", ids(rows), err)
		}
	})
}

// failStatement has the nth statement sent on db fail, counting from 1, and
// answers how many were sent.
func failStatement(t *testing.T, db *gorm.DB, nth *int) *int {
	t.Helper()
	sent := new(int)
	fail := func(tx *gorm.DB) {
		if *sent++; *sent == *nth {
			_ = tx.AddError(errInjected)
		}
	}
	cb := db.Callback()
	for _, err := range []error{
		cb.Query().Before("gorm:query").Register("test:fail", fail),
		cb.Row().Before("gorm:row").Register("test:fail", fail),
		cb.Raw().Before("gorm:raw").Register("test:fail", fail),
		cb.Create().Before("gorm:create").Register("test:fail", fail),
		cb.Delete().Before("gorm:delete").Register("test:fail", fail),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	return sent
}

// Whichever statement fails, its error is the answer and nothing is written.
func TestBlockerStatementsThatFail(t *testing.T) {
	for _, tc := range []struct {
		name       string
		statements int // on SQLite, which takes no lock
		call       func(ctx context.Context, r Repository) error
	}{
		{"change", 6, func(ctx context.Context, r Repository) error {
			return r.ChangeTaskBlockers(ctx, notStarted(1), []int64{3}, []int64{2}, 20)
		}},
		{"list both ways", 2, func(ctx context.Context, r Repository) error {
			_, _, err := r.ListTaskBlockers(ctx, tbUser, 1)
			return err
		}},
		{"list the waiting", 1, func(ctx context.Context, r Repository) error { _, err := r.ListWaitingTasks(ctx, 2); return err }},
		{"rows", 1, func(ctx context.Context, r Repository) error {
			_, err := r.ListTaskRows(ctx, tbUser, []int64{1})
			return err
		}},
		{"count", 1, func(ctx context.Context, r Repository) error {
			_, err := r.CountOpenBlockers(ctx, []int64{1})
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
				blockerTables(t, db)
				for id := int64(1); id <= 3; id++ {
					blockerTask(t, db, id, "notstarted")
				}
				link(t, db, [2]int64{1, 2})
				want := tc.statements
				if db.Name() == "postgres" && tc.name == "change" {
					want++
				}
				var nth int
				sent := failStatement(t, db, &nth)
				for i := 1; i <= want; i++ {
					nth, *sent = i, 0
					if err := tc.call(context.Background(), r); !errors.Is(err, errInjected) {
						t.Errorf("statement %d failing: %v, want its error", i, err)
					}
					nth = 0
					if got := blockersOf(t, db, 1); !slices.Equal(got, []int64{2}) {
						t.Fatalf("statement %d failing left task 1 waiting on %v, want 2", i, got)
					}
				}
				*sent = 0
				if err := tc.call(context.Background(), r); err != nil || *sent != want {
					t.Errorf("sent %d statements, %v; want %d", *sent, err, want)
				}
			})
		})
	}
}

// A task whose links cannot be written is not created either.
func TestATaskIsCreatedWithItsLinksOrNotAtAll(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		blockerTables(t, db)
		blockerTask(t, db, 1, "notstarted")
		if err := db.Migrator().DropTable(&model.TaskBlocker{}); err != nil {
			t.Fatal(err)
		}
		if _, err := r.CreateTask(context.Background(), model.Task{ID: 2, WorkspaceID: tbWorkspace, UserID: tbUser, Status: "notstarted", BlockerTaskIDs: []int64{1}}); err == nil {
			t.Fatal("the task was created without its link")
		}
		if n := countRows(db, &model.Task{}, "id = ?", 2); n != 0 {
			t.Error("the task was stored without its link")
		}
	})
}

// These run on every poll, list and status change: none may scan the links.
func TestBlockerQueriesUseAnIndex(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		if db.Name() != "sqlite" {
			t.Skip("Postgres plans a small table by scanning it")
		}
		ctx := context.Background()
		blockerTables(t, db)
		blockerTask(t, db, 1, "notstarted")
		type statement struct {
			sql  string
			vars []any
		}
		var sent []statement
		capture := func(tx *gorm.DB) {
			sent = append(sent, statement{tx.Statement.SQL.String(), slices.Clone(tx.Statement.Vars)})
		}
		cb := db.Callback()
		for _, err := range []error{
			cb.Query().After("gorm:query").Register("test:plan", capture),
			cb.Row().After("gorm:row").Register("test:plan", capture),
			cb.Delete().After("gorm:delete").Register("test:plan", capture),
		} {
			if err != nil {
				t.Fatal(err)
			}
		}
		if err := r.ChangeTaskBlockers(ctx, notStarted(1), []int64{2}, []int64{3}, 20); err != nil {
			t.Fatal(err)
		}
		if _, _, err := r.ListTaskBlockers(ctx, tbUser, 1); err != nil {
			t.Fatal(err)
		}
		if _, err := r.ListWaitingTasks(ctx, 1); err != nil {
			t.Fatal(err)
		}
		if _, err := r.CountOpenBlockers(ctx, []int64{1, 2}); err != nil {
			t.Fatal(err)
		}
		if _, err := r.GetNextTask(ctx, tbWorkspace, tbUser, []int64{0}); err != nil && !errors.Is(err, ErrNotFound) {
			t.Fatal(err)
		}
		if _, err := r.ListTasks(ctx, TaskFilter{WorkspaceID: tbWorkspace, Status: []string{"notstarted"}, Ready: true}, tbUser); err != nil {
			t.Fatal(err)
		}
		checked := 0
		for _, st := range slices.Clone(sent) {
			if !strings.Contains(st.sql, "task_blockers") {
				continue
			}
			checked++
			var plan []struct{ Detail string }
			if err := db.Raw("EXPLAIN QUERY PLAN "+st.sql, st.vars...).Scan(&plan).Error; err != nil {
				t.Fatal(err)
			}
			for _, step := range plan {
				// The chain itself is walked whole: it is the rows found so far.
				if strings.HasPrefix(step.Detail, "SCAN") && step.Detail != "SCAN c" && step.Detail != "SCAN chain" {
					t.Errorf("%s\n  scans: %s", st.sql, step.Detail)
				}
			}
		}
		if checked < 8 {
			t.Errorf("checked %d statements, want every one on the links", checked)
		}
	})
}

// Whatever takes a task away takes its links with it, both ways, and leaves
// the others.
func TestADeletedTaskTakesItsLinks(t *testing.T) {
	for _, tc := range []struct {
		name string
		call func(ctx context.Context, r Repository) error
	}{
		{"the task", func(ctx context.Context, r Repository) error {
			_, err := r.DeleteTask(ctx, tbWorkspace, 2, tbUser)
			return err
		}},
		{"its workspace", func(ctx context.Context, r Repository) error {
			_, err := r.DeleteWorkspace(ctx, tbWorkspace, tbUser)
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
				if err := db.AutoMigrate(model.Migrated()...); err != nil {
					t.Fatal(err)
				}
				mustCreate(t, db, &model.Workspace{ID: tbWorkspace, UserID: tbUser})
				blockerTask(t, db, 2, "notstarted")
				for _, id := range []int64{1, 3, 4} {
					mustCreate(t, db, &model.Task{ID: id, WorkspaceID: tbWorkspace + 1, UserID: tbUser, Status: "notstarted"})
				}
				link(t, db, [2]int64{2, 1}, [2]int64{3, 2}, [2]int64{4, 3})
				if err := tc.call(context.Background(), r); err != nil {
					t.Fatal(err)
				}
				var left []model.TaskBlocker
				if err := db.Find(&left).Error; err != nil {
					t.Fatal(err)
				}
				if len(left) != 1 || left[0].TaskID != 4 {
					t.Errorf("links left: %+v, want task 4's alone", left)
				}
			})
		})
	}
}

// The clean-up of old tasks releases nothing by itself: a rejected task stays
// while an unfinished one waits on it.
func TestCleanUpKeepsARejectedTaskSomebodyWaitsOn(t *testing.T) {
	for _, tc := range []struct {
		name, blocker, waiting string
		goes                   bool
	}{
		{"rejected, and waited on", "rejected", "notstarted", false},
		{"rejected, its waiting task finished", "rejected", "completed", true},
		{"completed, and waited on", "completed", "notstarted", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
				ctx := context.Background()
				if err := db.AutoMigrate(model.Migrated()...); err != nil {
					t.Fatal(err)
				}
				mustCreate(t, db, &model.Task{ID: 1, WorkspaceID: tbWorkspace, UserID: tbUser, Status: tc.blocker, CreatedAt: ftOld.Local(), UpdatedAt: ftOld.Local()})
				blockerTask(t, db, 2, tc.waiting)
				link(t, db, [2]int64{2, 1})
				listed, err := r.ListFinishedTasks(ctx, tbUser, ftBefore, 0, 10)
				if err != nil {
					t.Fatal(err)
				}
				if got := len(listed) == 1; got != tc.goes {
					t.Errorf("listed for deletion: %v, want %v", got, tc.goes)
				}
				docs, err := docsStamp(db)
				if err != nil {
					t.Fatal(err)
				}
				_, err = r.DeleteFinishedTask(ctx, tbWorkspace, 1, tbUser, ftBefore, docs)
				if tc.goes && err != nil || !tc.goes && !errors.Is(err, ErrNotFound) {
					t.Errorf("deleting it: %v, want it to go: %v", err, tc.goes)
				}
				if open, err := r.CountOpenBlockers(ctx, []int64{2}); err != nil || (open[2] == 1) == tc.goes {
					t.Errorf("open blockers after: %v, %v", open, err)
				}
			})
		})
	}
}

// A deletion that fails at any statement deletes neither the task nor a link.
func TestADeletionThatFailsKeepsTheLinks(t *testing.T) {
	for name, call := range map[string]func(ctx context.Context, r Repository, docs model.DocsStamp) error{
		"by hand": func(ctx context.Context, r Repository, _ model.DocsStamp) error {
			_, err := r.DeleteTask(ctx, tbWorkspace, 1, tbUser)
			return err
		},
		"by the clean-up": func(ctx context.Context, r Repository, docs model.DocsStamp) error {
			_, err := r.DeleteFinishedTask(ctx, tbWorkspace, 1, tbUser, ftBefore, docs)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
				if err := db.AutoMigrate(model.Migrated()...); err != nil {
					t.Fatal(err)
				}
				mustCreate(t, db, &model.Task{ID: 1, WorkspaceID: tbWorkspace, UserID: tbUser, Status: "completed", CreatedAt: ftOld.Local(), UpdatedAt: ftOld.Local()})
				blockerTask(t, db, 2, "notstarted")
				link(t, db, [2]int64{2, 1})
				docs, err := docsStamp(db)
				if err != nil {
					t.Fatal(err)
				}
				nth := 0
				sent := failStatement(t, db, &nth)
				for i := 1; ; i++ {
					nth, *sent = i, 0
					err := call(context.Background(), r, docs)
					reached := *sent >= i
					nth = 0
					if !reached {
						if err != nil || len(blockersOf(t, db, 2)) != 0 {
							t.Errorf("with nothing failing: %v, links %v", err, blockersOf(t, db, 2))
						}
						return
					}
					if !errors.Is(err, errInjected) || !slices.Equal(blockersOf(t, db, 2), []int64{1}) || countRows(db, &model.Task{}, "id = 1") != 1 {
						t.Fatalf("statement %d failing: %v, links %v; want its error and nothing deleted", i, err, blockersOf(t, db, 2))
					}
				}
			})
		})
	}
}
