// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/attribution"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

const (
	pauseAccount = int64(1000)
	pauseLeaver  = int64(2000)
	pauseStays   = int64(3000)
)

func pauseDB(t *testing.T, fn func(t *testing.T, db *gorm.DB, r Repository)) {
	t.Helper()
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		if err := db.AutoMigrate(&model.Task{}, &model.Message{}, &model.ToolCall{}, &model.TaskStateTransition{}, &model.TaskLatency{}, &model.AccountLeaver{}, &model.AccountDeletion{}); err != nil {
			t.Fatal(err)
		}
		fn(t, db, r)
	})
}

func dueAsBefore(_ string, dueAt int64) int64 { return dueAt }

func statuses(t *testing.T, db *gorm.DB) map[int64]string {
	t.Helper()
	var tasks []model.Task
	if err := db.Find(&tasks).Error; err != nil {
		t.Fatal(err)
	}
	out := map[int64]string{}
	for _, task := range tasks {
		out[task.ID] = task.Status
	}
	return out
}

func TestTheWaitingWorkOfSomebodyWhoLeavesIsPaused(t *testing.T) {
	pauseDB(t, func(t *testing.T, db *gorm.DB, _ Repository) {
		want := map[int64]string{}
		add := func(id int64, status, after string, set func(*model.Task)) {
			task := model.Task{ID: id, CreatedAt: dbT0.Add(time.Duration(id) * time.Second), UserID: pauseAccount, WorkspaceID: 10,
				Assignee: "agent", Status: status, MadeForUserID: pauseLeaver, ChangedForUserID: pauseLeaver}
			if status == "cron" {
				task.CronSchedule = "0 9 * * *"
			}
			if set != nil {
				set(&task)
			}
			mustCreate(t, db, &task)
			want[id] = after
		}
		by := func(created, changed int64) func(*model.Task) {
			return func(task *model.Task) { task.MadeForUserID, task.ChangedForUserID = created, changed }
		}
		add(1, "cron", "paused", nil)
		add(2, "cron", "paused", by(pauseLeaver, pauseStays))
		add(3, "cron", "paused", by(pauseAccount, pauseLeaver))
		add(4, "notstarted", "paused", nil)
		add(5, "cron", "cron", by(pauseStays, pauseStays))
		add(6, "cron", "cron", by(0, 0))
		add(7, "notstarted", "notstarted", by(pauseStays, pauseAccount))
		add(8, "notstarted", "notstarted", func(task *model.Task) { task.Assignee = "human" })
		add(9, "ongoing", "ongoing", nil)
		add(10, "blocked", "blocked", nil)
		add(11, "completed", "completed", nil)
		add(12, "cron", "cron", func(task *model.Task) { task.UserID = pauseLeaver })
		add(13, "cron", "cron", func(task *model.Task) { task.UserID = pauseStays })
		// A run an older server made names nobody, but its schedule does.
		add(14, "notstarted", "paused", func(task *model.Task) {
			task.MadeForUserID, task.ChangedForUserID, task.ParentID = 0, 0, 1
		})
		add(15, "notstarted", "notstarted", func(task *model.Task) {
			task.MadeForUserID, task.ChangedForUserID, task.ParentID = 0, 0, 5
		})
		// A row that names only its creator is theirs, until it is somebody's.
		creator := func(madeFor int64) func(*model.Task) {
			return func(task *model.Task) {
				task.CreatedByUserID, task.MadeForUserID, task.ChangedForUserID = pauseLeaver, madeFor, 0
			}
		}
		add(16, "cron", "paused", creator(0))
		add(17, "cron", "cron", creator(pauseStays))

		pause := func() (n int64) {
			t.Helper()
			err := db.Transaction(func(tx *gorm.DB) (err error) {
				n, err = PauseTasksOf(tx, pauseAccount, pauseLeaver, dbT0)
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			return n
		}
		if n := pause(); n != 6 {
			t.Errorf("paused %d, want 6", n)
		}
		if got := statuses(t, db); !maps.Equal(got, want) {
			t.Errorf("got  %v\nwant %v", got, want)
		}
		if n := countRows(db, &model.TaskStateTransition{}, "to_state = ?", model.TaskStateFromStatus("paused")); n != 6 {
			t.Errorf("%d rows of history, want 6", n)
		}
		if n := pause(); n != 0 {
			t.Errorf("paused %d again, want none", n)
		}
	})
}

func TestNothingIsPausedInTheirOwnAccount(t *testing.T) {
	pauseDB(t, func(t *testing.T, db *gorm.DB, _ Repository) {
		mustCreate(t, db, &model.Task{ID: 1, UserID: pauseAccount, WorkspaceID: 10, Assignee: "agent", Status: "cron", MadeForUserID: pauseAccount, ChangedForUserID: pauseAccount})
		if n, err := PauseTasksOf(db, pauseAccount, pauseAccount, dbT0); n != 0 || err != nil {
			t.Errorf("paused %d, %v", n, err)
		}
		if got := statuses(t, db)[1]; got != "cron" {
			t.Errorf("status %s, want cron", got)
		}
	})
}

func TestATaskNamesWhoMadeAndWhoChangedItLast(t *testing.T) {
	pauseDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		people := func(id int64) [2]int64 {
			t.Helper()
			var task model.Task
			if err := db.Take(&task, id).Error; err != nil {
				t.Fatal(err)
			}
			return [2]int64{task.MadeForUserID, task.ChangedForUserID}
		}
		as := func(person int64) (ctx context.Context) { return attribution.WithPerson(t.Context(), person) }
		create := func(ctx context.Context, id int64, status string) model.Task {
			t.Helper()
			task, err := r.CreateTask(ctx, model.Task{ID: id, CreatedAt: dbT0.Add(time.Duration(id) * time.Second), UserID: pauseAccount, WorkspaceID: 10, Assignee: "agent", Status: status, CronSchedule: "0 9 * * *"})
			if err != nil {
				t.Fatal(err)
			}
			return task
		}
		check := func(what string, id int64, want [2]int64) {
			t.Helper()
			if got := people(id); got != want {
				t.Errorf("%s: %v, want %v", what, got, want)
			}
		}
		made := create(as(pauseLeaver), 1, "cron")
		check("made", 1, [2]int64{pauseLeaver, pauseLeaver})
		if made.MadeForUserID != pauseLeaver {
			t.Error("the task answered does not name who made it")
		}
		if _, err := r.UpdateTask(as(pauseStays), model.Task{ID: 1, SortOrder: 3}, "SortOrder"); err != nil {
			t.Fatal(err)
		}
		check("only moved in the list", 1, [2]int64{pauseLeaver, pauseLeaver})
		if _, err := r.UpdateTask(as(pauseStays), model.Task{ID: 1, Title: "new"}, "Title"); err != nil {
			t.Fatal(err)
		}
		check("changed", 1, [2]int64{pauseLeaver, pauseStays})
		if _, err := r.UpdateTask(t.Context(), model.Task{ID: 1, Title: "newer"}, "Title"); err != nil {
			t.Fatal(err)
		}
		check("changed by nobody known", 1, [2]int64{pauseLeaver, pauseStays})

		create(t.Context(), 2, "cron")
		check("made by nobody known", 2, [2]int64{0, 0})

		// What an agent makes while it works on a person's task is that person's.
		create(as(pauseLeaver), 3, "ongoing")
		agent := attribution.WithWorkspace(t.Context(), 10)
		create(agent, 4, "cron")
		check("made by an agent at work", 4, [2]int64{pauseLeaver, pauseLeaver})
		if _, err := r.UpdateTask(agent, model.Task{ID: 2, Title: "new"}, "Title"); err != nil {
			t.Fatal(err)
		}
		check("changed by an agent at work", 2, [2]int64{0, pauseLeaver})
		create(attribution.WithWorkspace(t.Context(), 11), 5, "cron")
		check("made by an agent with no task", 5, [2]int64{0, 0})
	})
}

func TestAPausedTaskGoesOnOnlyWhenStartedAgain(t *testing.T) {
	pauseDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := t.Context()
		const daily, once = "0 9 * * *", "0 9 1 11 *"
		old := dbT0.Add(-72 * time.Hour).Unix()
		for id, spec := range map[int64]string{1: daily, 2: once, 3: ""} {
			mustCreate(t, db, &model.Task{ID: id, CreatedAt: dbT0.Add(time.Duration(id) * time.Second), UserID: pauseAccount, WorkspaceID: 10, Assignee: "agent", Status: "paused", CronSchedule: spec, CronDueAt: old, MadeForUserID: pauseLeaver})
		}
		mustCreate(t, db, &model.Task{ID: 4, UserID: pauseStays, WorkspaceID: 11, Assignee: "agent", Status: "paused"})
		mustCreate(t, db, &model.Task{ID: 5, UserID: pauseAccount, WorkspaceID: 10, Assignee: "agent", Status: "completed"})

		for _, status := range []string{"ongoing", "notstarted", "completed", "cron"} {
			if _, err := r.UpdateTask(ctx, model.Task{ID: 3, Status: status}, "Status"); !errors.Is(err, ErrTaskPaused) {
				t.Errorf("moved to %s: %v, want ErrTaskPaused", status, err)
			}
		}
		if next, err := r.GetNextTask(ctx, 10, pauseAccount, []int64{0}); !errors.Is(err, ErrNotFound) {
			t.Errorf("an agent is offered task %d, %v", next.ID, err)
		}
		if ran, err := r.SystemCreateCronRun(ctx, model.Task{ID: 20, CreatedAt: dbT0, UserID: pauseAccount, WorkspaceID: 10, ParentID: 1, Status: "notstarted"}); ran || err != nil {
			t.Errorf("a run of a paused schedule: %v, %v", ran, err)
		}
		if n, err := r.CountPausedTasks(ctx, pauseAccount); n != 3 || err != nil {
			t.Errorf("%d paused, %v, want 3", n, err)
		}
		listed, err := r.ListPausedTasks(ctx, pauseAccount, 2)
		if len(listed) != 2 || err != nil {
			t.Errorf("listed %d, %v, want 2", len(listed), err)
		}

		started, err := r.StartPausedTasks(ctx, pauseAccount, pauseStays, []int64{1, 2, 3, 4, 5}, dbT0, func(spec string, dueAt int64) int64 { return dueAt + int64(len(spec)) })
		if err != nil || len(started) != 3 {
			t.Fatalf("started %d, %v, want 3", len(started), err)
		}
		if got, want := statuses(t, db), map[int64]string{1: "cron", 2: "cron", 3: "notstarted", 4: "paused", 5: "completed"}; !maps.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
		var tasks []model.Task
		if err := db.Order("id").Find(&tasks, []int64{1, 2, 3}).Error; err != nil {
			t.Fatal(err)
		}
		for _, task := range tasks {
			if task.MadeForUserID != pauseStays || task.ChangedForUserID != pauseStays {
				t.Errorf("task %d is %d's and %d's, want its starter's", task.ID, task.MadeForUserID, task.ChangedForUserID)
			}
		}
		if tasks[0].CronDueAt != old+int64(len(daily)) || tasks[1].CronDueAt != old+int64(len(once)) || tasks[2].CronDueAt != old {
			t.Errorf("due at %d, %d and %d, want the schedules as told and the other as it was", tasks[0].CronDueAt, tasks[1].CronDueAt, tasks[2].CronDueAt)
		}
		if again, err := r.StartPausedTasks(ctx, pauseAccount, pauseStays, []int64{1, 2, 3}, dbT0, dueAsBefore); len(again) != 0 || err != nil {
			t.Errorf("started %d again, %v", len(again), err)
		}
	})
}

func TestWhatIsMadeForSomebodyGoneIsPausedAsItIsMade(t *testing.T) {
	pauseDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		n := int64(0)
		create := func(ctx context.Context, account int64, status, assignee string) string {
			t.Helper()
			n++
			made, err := r.CreateTask(ctx, model.Task{ID: n, CreatedAt: dbT0.Add(time.Duration(n) * time.Second), UserID: account, WorkspaceID: account, Assignee: assignee, Status: status})
			if err != nil {
				t.Fatal(err)
			}
			if stored := statuses(t, db)[n]; stored != made.Status {
				t.Errorf("answered %s, stored %s", made.Status, stored)
			}
			return made.Status
		}
		check := func(what, got, want string) {
			t.Helper()
			if got != want {
				t.Errorf("%s: %s, want %s", what, got, want)
			}
		}
		theirs := attribution.WithPerson(t.Context(), pauseLeaver)
		check("their running task", create(theirs, pauseAccount, "ongoing", "agent"), "ongoing")
		if _, err := PauseTasksOf(db, pauseAccount, pauseLeaver, dbT0); err != nil {
			t.Fatal(err)
		}
		agent := attribution.WithWorkspace(t.Context(), pauseAccount)
		check("the running task", statuses(t, db)[1], "ongoing")
		check("a schedule its agent makes", create(agent, pauseAccount, "cron", "agent"), "paused")
		check("a task its agent makes", create(agent, pauseAccount, "notstarted", "agent"), "paused")
		check("a task its agent makes for a person", create(agent, pauseAccount, "notstarted", "human"), "notstarted")
		check("a request under way as they left", create(theirs, pauseAccount, "cron", "agent"), "paused")
		check("their own account", create(theirs, pauseLeaver, "cron", "agent"), "cron")
		check("another account they work on", create(theirs, pauseStays, "cron", "agent"), "cron")

		others := create(attribution.WithPerson(t.Context(), pauseStays), pauseAccount, "cron", "agent")
		check("somebody else's", others, "cron")
		if _, err := r.UpdateTask(agent, model.Task{ID: n, Title: "new"}, "Title"); err != nil {
			t.Fatal(err)
		}
		check("somebody else's, changed by that agent", statuses(t, db)[n], "paused")

		if err := MemberAdded(db, pauseAccount, pauseLeaver); err != nil {
			t.Fatal(err)
		}
		check("once they work there again", create(theirs, pauseAccount, "cron", "agent"), "cron")
		check("what was paused before", statuses(t, db)[2], "paused")

		mustCreate(t, db, &model.AccountDeletion{UserID: pauseLeaver, DeletedAt: dbT0})
		check("once their account is deleted", create(theirs, pauseAccount, "cron", "agent"), "paused")
	})
}

// A task saved while its person leaves is either seen by the pausing, or
// paused as it is saved.
func TestATaskSavedWhileItsPersonLeavesIsPaused(t *testing.T) {
	pauseDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		theirs := attribution.WithPerson(t.Context(), pauseLeaver)
		mustCreate(t, db, &model.Task{ID: 1000, UserID: pauseAccount, WorkspaceID: 10, Assignee: "agent", Status: "cron", CronSchedule: "0 9 * * *", MadeForUserID: pauseLeaver})
		for round := range int64(15) {
			if err := MemberAdded(db, pauseAccount, pauseLeaver); err != nil {
				t.Fatal(err)
			}
			var wg sync.WaitGroup
			errs := make(chan error, 8)
			for i := range int64(4) {
				wg.Go(func() {
					id := round*10 + i + 1
					_, err := r.CreateTask(theirs, model.Task{ID: id, CreatedAt: dbT0.Add(time.Duration(id) * time.Second), UserID: pauseAccount, WorkspaceID: 10, Assignee: "agent", Status: "notstarted"})
					errs <- err
				})
			}
			wg.Go(func() {
				_, err := r.UpdateTask(theirs, model.Task{ID: 1000, Title: "new"}, "Title")
				errs <- err
			})
			wg.Go(func() {
				errs <- db.Transaction(func(tx *gorm.DB) error {
					_, err := PauseTasksOf(tx, pauseAccount, pauseLeaver, dbT0)
					return err
				})
			})
			wg.Wait()
			close(errs)
			for err := range errs {
				if err != nil {
					t.Fatal(err)
				}
			}
			for id, status := range statuses(t, db) {
				if status != "paused" {
					t.Fatalf("round %d: task %d is %s", round, id, status)
				}
			}
			if _, err := r.StartPausedTasks(t.Context(), pauseAccount, pauseLeaver, []int64{1000}, dbT0, dueAsBefore); err != nil {
				t.Fatal(err)
			}
		}
	})
}

// A client that does not know the status asks for "cron" and "notstarted", and
// finds the paused tasks there and in their counts.
func TestPausedTasksAreListedAndCountedWhereTheyWere(t *testing.T) {
	pauseDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		const ws = int64(10)
		for id, task := range map[int64]model.Task{
			1: {Status: "cron", CronSchedule: "0 9 * * *"}, 2: {Status: "paused", CronSchedule: "0 9 * * *"},
			3: {Status: "notstarted"}, 4: {Status: "paused"}, 5: {Status: "ongoing"},
		} {
			task.ID, task.UserID, task.WorkspaceID, task.Assignee = id, pauseAccount, ws, "agent"
			mustCreate(t, db, &task)
		}
		for _, tc := range []struct {
			status []string
			with   bool
			want   []int64
		}{
			{[]string{"cron"}, true, []int64{1, 2}},
			{[]string{"cron"}, false, []int64{1}},
			{[]string{"notstarted"}, true, []int64{3, 4}},
			{[]string{"ongoing", "blocked", "notstarted", "cron"}, true, []int64{1, 2, 3, 4, 5}},
			{[]string{"ongoing"}, true, []int64{5}},
			{[]string{"paused"}, true, []int64{2, 4}},
			{[]string{"paused", "cron"}, true, []int64{1, 2, 4}},
		} {
			tasks, err := r.ListTasks(t.Context(), TaskFilter{WorkspaceID: ws, Status: tc.status, WithPaused: tc.with}, pauseAccount)
			if err != nil {
				t.Fatal(err)
			}
			var got []int64
			for _, task := range tasks {
				got = append(got, task.ID)
			}
			slices.Sort(got)
			if !slices.Equal(got, tc.want) {
				t.Errorf("%v (with paused %v) lists %v, want %v", tc.status, tc.with, got, tc.want)
			}
		}
		counts, err := r.GetWorkspaceTaskCountsByCategory(t.Context(), ws, pauseAccount)
		if err != nil || counts["scheduled"] != 2 || counts["notstarted"] != 2 || counts["queued"] != 1 {
			t.Errorf("counts %v, %v, want 2 scheduled, 2 not started, 1 queued", counts, err)
		}
	})
}

func TestWhatWouldBePausedIsCounted(t *testing.T) {
	pauseDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		for id, task := range map[int64]model.Task{
			1: {Status: "cron", MadeForUserID: pauseLeaver}, 2: {Status: "notstarted", ChangedForUserID: pauseLeaver},
			3: {Status: "ongoing", MadeForUserID: pauseLeaver}, 4: {Status: "cron", MadeForUserID: pauseStays}, 5: {Status: "cron"},
		} {
			task.ID, task.UserID, task.WorkspaceID, task.Assignee = id, pauseAccount, 10, "agent"
			mustCreate(t, db, &task)
		}
		for person, want := range map[int64]int64{pauseLeaver: 2, pauseStays: 1, pauseAccount: 0, 0: 0} {
			if n, err := CountTasksToPause(db, pauseAccount, person); n != want || err != nil {
				t.Errorf("%d for %d, %v, want %d", n, person, err, want)
			}
		}
		if paused, err := PauseTasksOf(db, pauseAccount, pauseLeaver, dbT0); paused != 2 || err != nil {
			t.Errorf("paused %d, %v, want the 2 counted", paused, err)
		}
	})
}

func TestDeletingAnAccountPausesWhatItLeftInOthers(t *testing.T) {
	forEachKept(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		mustCreate(t, db, &model.User{ID: pauseLeaver, Email: "l@example.com"}, &model.User{ID: pauseAccount, Email: "a@example.com"})
		for id, task := range map[int64]model.Task{
			1: {UserID: pauseAccount, Status: "cron", MadeForUserID: pauseLeaver},
			2: {UserID: pauseStays, Status: "notstarted", ChangedForUserID: pauseLeaver},
			3: {UserID: pauseAccount, Status: "cron", MadeForUserID: pauseStays},
			4: {UserID: pauseAccount, Status: "ongoing", MadeForUserID: pauseLeaver},
		} {
			task.ID, task.WorkspaceID, task.Assignee = id, 10, "agent"
			mustCreate(t, db, &task)
		}
		if err := r.DeleteAccount(t.Context(), pauseLeaver, dbT0); err != nil {
			t.Fatal(err)
		}
		if got, want := statuses(t, db), map[int64]string{1: "paused", 2: "paused", 3: "cron", 4: "ongoing"}; !maps.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})
}

// Each statement of the pausing, failed in turn, leaves nothing half done.
func TestAFailureWhilePausingChangesNothing(t *testing.T) {
	pauseDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		mustCreate(t, db, &model.Task{ID: 1, UserID: pauseAccount, WorkspaceID: 10, Assignee: "agent", Status: "cron", MadeForUserID: pauseLeaver},
			&model.Task{ID: 2, UserID: pauseAccount, WorkspaceID: 10, Assignee: "agent", Status: "notstarted", MadeForUserID: pauseLeaver},
			&model.Task{ID: 3, UserID: pauseAccount, WorkspaceID: 10, Assignee: "agent", Status: "paused"},
			&model.Task{ID: 4, UserID: pauseAccount, WorkspaceID: 10, Assignee: "agent", Status: "ongoing", MadeForUserID: pauseLeaver})
		before := statuses(t, db)
		boom := errors.New("boom")
		agent := attribution.WithWorkspace(t.Context(), 10)
		for name, change := range map[string]func() error{
			"pausing": func() error {
				return db.Transaction(func(tx *gorm.DB) error {
					_, err := PauseTasksOf(tx, pauseAccount, pauseLeaver, dbT0)
					return err
				})
			},
			"pausing everywhere": func() error {
				return db.Transaction(func(tx *gorm.DB) error { return pauseEverywhere(tx, pauseLeaver, dbT0) })
			},
			"starting again": func() error {
				_, err := r.StartPausedTasks(t.Context(), pauseAccount, pauseStays, []int64{3}, dbT0, dueAsBefore)
				return err
			},
			"creating": func() error {
				_, err := r.CreateTask(agent, model.Task{ID: 9, UserID: pauseAccount, WorkspaceID: 10, Assignee: "agent", Status: "notstarted"})
				return err
			},
			"changing": func() error {
				_, err := r.UpdateTask(agent, model.Task{ID: 1, Title: "new"}, "Title")
				return err
			},
		} {
			// Until a run meets no failure, it has been failed at each step.
			for at := 1; ; at++ {
				n := 0
				fail := func(tx *gorm.DB) {
					// A query inside another is built here, and not run.
					if tx.DryRun {
						return
					}
					if n++; n == at {
						tx.Error = boom
					}
				}
				cb := db.Callback()
				for _, err := range []error{
					cb.Query().After("gorm:query").Register("fail", fail), cb.Update().After("gorm:update").Register("fail", fail),
					cb.Create().After("gorm:create").Register("fail", fail), cb.Row().After("gorm:row").Register("fail", fail), cb.Raw().After("gorm:raw").Register("fail", fail),
				} {
					if err != nil {
						t.Fatal(err)
					}
				}
				err := change()
				for _, remove := range []func(string) error{cb.Query().Remove, cb.Update().Remove, cb.Create().Remove, cb.Row().Remove, cb.Raw().Remove} {
					if err := remove("fail"); err != nil {
						t.Fatal(err)
					}
				}
				if n < at {
					if err != nil {
						t.Errorf("%s, unhindered: %v", name, err)
					}
					break
				}
				if !errors.Is(err, boom) {
					t.Errorf("%s, failed at %d: %v", name, at, err)
				}
				if got := statuses(t, db); !maps.Equal(got, before) {
					t.Fatalf("%s, failed at %d, left %v, want %v", name, at, got, before)
				}
			}
			// Back to where each begins.
			if err := errors.Join(db.Where("id = 9").Delete(&model.Task{}).Error, db.Where("1 = 1").Delete(&model.AccountLeaver{}).Error); err != nil {
				t.Fatal(err)
			}
			for id, status := range before {
				if err := db.Model(&model.Task{ID: id}).UpdateColumn("status", status).Error; err != nil {
					t.Fatal(err)
				}
			}
		}
	})
}
