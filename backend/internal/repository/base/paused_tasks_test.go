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
		if err := db.AutoMigrate(&model.Task{}, &model.Message{}, &model.ToolCall{}, &model.TaskStateTransition{}, &model.TaskLatency{}, &model.AccountLeaver{}, &model.AccountDeletion{}, &model.Workspace{}); err != nil {
			t.Fatal(err)
		}
		fn(t, db, r)
	})
}

func dueAsBefore(spec string, dueAt int64, _ time.Time) (string, int64) { return spec, dueAt }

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

		pause := func() int {
			t.Helper()
			var paused []model.Task
			err := db.Transaction(func(tx *gorm.DB) (err error) {
				paused, err = PauseTasksOf(tx, pauseAccount, pauseLeaver, dbT0)
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			return len(paused)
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

// An add-on may hand over a tx it has asked something with.
func TestPausingAsksNothingOfTheCallersTx(t *testing.T) {
	pauseDB(t, func(t *testing.T, db *gorm.DB, _ Repository) {
		mustCreate(t, db, &model.Task{ID: 1, UserID: pauseAccount, WorkspaceID: 10, Assignee: "agent", Status: "cron", MadeForUserID: pauseLeaver})
		if paused, err := PauseTasksOf(db.Where("1 = 0"), pauseAccount, pauseLeaver, dbT0); len(paused) != 1 || err != nil {
			t.Errorf("paused %d, %v, want 1", len(paused), err)
		}
		if err := MemberAdded(db.Where("1 = 0"), pauseAccount, pauseLeaver); err != nil {
			t.Fatal(err)
		}
		if n := countRows(db, &model.AccountLeaver{}, "user_id = ?", pauseAccount); n != 0 {
			t.Errorf("%d still noted as gone, want none", n)
		}
	})
}

func TestNothingIsPausedInTheirOwnAccount(t *testing.T) {
	pauseDB(t, func(t *testing.T, db *gorm.DB, _ Repository) {
		mustCreate(t, db, &model.Task{ID: 1, UserID: pauseAccount, WorkspaceID: 10, Assignee: "agent", Status: "cron", MadeForUserID: pauseAccount, ChangedForUserID: pauseAccount})
		if n, err := PauseTasksOf(db, pauseAccount, pauseAccount, dbT0); len(n) != 0 || err != nil {
			t.Errorf("paused %d, %v", len(n), err)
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
		mustCreate(t, db, &model.Task{ID: 30, UserID: pauseAccount, WorkspaceID: 12, Assignee: "agent", Status: "ongoing", CreatedByUserID: pauseLeaver})
		create(attribution.WithWorkspace(t.Context(), 12), 31, "cron")
		check("made by an agent on a task that names only its creator", 31, [2]int64{pauseLeaver, 0})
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
		if pending, scheduled, err := r.GetGlobalTaskStats(ctx, pauseAccount); pending != 1 || scheduled != 2 || err != nil {
			t.Errorf("%d pending and %d scheduled, %v, want 1 and 2", pending, scheduled, err)
		}
		// The longest paused first, whatever was written in one since.
		for id, days := range map[int64]time.Duration{1: 3, 2: 1, 3: 2} {
			mustCreate(t, db, &model.TaskStateTransition{UserID: pauseAccount, WorkspaceID: 10, TaskID: id, ToState: model.TaskStatePaused, CreatedAt: dbT0.Add(-days * 24 * time.Hour)})
		}
		if err := db.Model(&model.Task{ID: 1}).UpdateColumn("updated_at", dbT0.Add(time.Hour)).Error; err != nil {
			t.Fatal(err)
		}
		listed, err := r.ListPausedTasks(ctx, pauseAccount, 2)
		if len(listed) != 2 || err != nil || listed[0].ID != 1 || !listed[0].PausedAt.Equal(dbT0.Add(-72*time.Hour)) || listed[1].ID != 3 {
			t.Errorf("listed %+v, %v, want 1 and 3", listed, err)
		}

		started, err := r.StartPausedTasks(ctx, pauseAccount, pauseStays, []int64{1, 2, 3, 4, 5}, dbT0, func(spec string, dueAt int64, paused time.Time) (string, int64) {
			return spec, dueAt + dbT0.Unix() - paused.Unix()
		})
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
		if tasks[0].CronDueAt != old+3*24*3600 || tasks[1].CronDueAt != old+24*3600 || tasks[2].CronDueAt != old {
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
			// Somebody who is gone starts nothing, not even what waits.
			if _, err := r.StartPausedTasks(t.Context(), pauseAccount, pauseLeaver, []int64{1000}, dbT0, dueAsBefore); !errors.Is(err, ErrTaskPaused) {
				t.Fatalf("somebody gone starts it: %v", err)
			}
			if err := MemberAdded(db, pauseAccount, pauseLeaver); err != nil {
				t.Fatal(err)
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
		if paused, err := PauseTasksOf(db, pauseAccount, pauseLeaver, dbT0); len(paused) != 2 || err != nil {
			t.Errorf("paused %d, %v, want the 2 counted", len(paused), err)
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

// A deletion that cannot pause, or cannot clear who left, deletes nothing.
func TestADeletionThatCannotPauseDeletesNothing(t *testing.T) {
	forEachKept(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		mustCreate(t, db, &model.User{ID: pauseLeaver, Email: "l@example.com"},
			&model.Task{ID: 1, UserID: pauseAccount, WorkspaceID: 10, Assignee: "agent", Status: "cron", MadeForUserID: pauseLeaver},
			&model.AccountLeaver{UserID: pauseStays, MemberUserID: pauseLeaver, LeftAt: dbT0})
		boom := errors.New("boom")
		cb := db.Callback()
		// The leavers' rows are written as it pauses. They are cleared after,
		// the account's own first, and then the person's in others.
		fail := func(tx *gorm.DB) {
			if tx.Statement.Table == "account_leavers" {
				_ = tx.AddError(boom)
			}
		}
		clears := 0
		failSecond := func(tx *gorm.DB) {
			if tx.Statement.Table == "account_leavers" {
				if clears++; clears == 2 {
					_ = tx.AddError(boom)
				}
			}
		}
		if err := errors.Join(cb.Create().Before("gorm:create").Register("fail", fail), cb.Delete().Before("gorm:delete").Register("fail", failSecond)); err != nil {
			t.Fatal(err)
		}
		if err := r.DeleteAccount(t.Context(), pauseLeaver, dbT0); !errors.Is(err, boom) {
			t.Errorf("deleted, though nothing could be paused: %v", err)
		}
		if gone, err := r.AccountDeleted(t.Context(), pauseLeaver); gone || err != nil || statuses(t, db)[1] != "cron" {
			t.Errorf("half deleted: %v, %v, %v", gone, err, statuses(t, db))
		}
		if err := errors.Join(cb.Create().Remove("fail"), r.DeleteAccount(t.Context(), pauseLeaver, dbT0)); err != nil {
			t.Fatal(err)
		}
		if _, err := r.ClearDeletedAccount(t.Context(), pauseLeaver, dbT0); !errors.Is(err, boom) {
			t.Errorf("cleared, though who left could not be: %v", err)
		}
		if err := cb.Delete().Remove("fail"); err != nil {
			t.Fatal(err)
		}
		if _, err := r.ClearDeletedAccount(t.Context(), pauseLeaver, dbT0); err != nil {
			t.Fatal(err)
		}
		var left int64
		if err := db.Model(&model.AccountLeaver{}).Count(&left).Error; err != nil || left != 0 {
			t.Errorf("%d leavers left, %v", left, err)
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
		if err := db.AutoMigrate(&model.EventTrigger{}, &model.Workflow{}, &model.WorkflowStep{}); err != nil {
			t.Fatal(err)
		}
		mustCreate(t, db, &model.EventTrigger{ID: 1, UserID: pauseAccount, EventID: 2, WorkspaceID: 10, Title: "t"},
			&model.Workflow{ID: 3, UserID: pauseAccount, Name: "w"}, &model.Workflow{ID: 5, UserID: pauseAccount, Name: "x"}, &model.Workflow{ID: 6, UserID: pauseAccount, Name: "y"},
			&model.WorkflowStep{ID: 10, WorkflowID: 6, UserID: pauseAccount, EventID: 2, WorkspaceID: 10, Title: "s"},
			&model.WorkflowStep{ID: 4, WorkflowID: 3, UserID: pauseAccount, EventID: 2, WorkspaceID: 10, Title: "s"})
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
			"listing": func() error {
				_, err := r.ListPausedTasks(t.Context(), pauseAccount, 5)
				return err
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
			"a new trigger": func() error {
				_, err := r.CreateEventTrigger(agent, model.EventTrigger{ID: 9, UserID: pauseAccount, EventID: 2, WorkspaceID: 10, Title: "t"})
				return err
			},
			"a changed trigger": func() error {
				_, err := r.UpdateEventTrigger(agent, 1, pauseAccount, model.EventTrigger{Title: "u"}, "Title")
				return err
			},
			"a task another made": func() error {
				_, err := r.UpdateTask(attribution.WithPerson(t.Context(), pauseStays), model.Task{ID: 1, Title: "new"}, "Title")
				return err
			},
			"a trigger another made": func() error {
				if err := db.Model(&model.EventTrigger{ID: 1}).UpdateColumn("made_for_user_id", pauseLeaver).Error; err != nil {
					return err
				}
				_, err := r.UpdateEventTrigger(attribution.WithPerson(t.Context(), pauseStays), 1, pauseAccount, model.EventTrigger{Title: "u"}, "Title")
				return err
			},
			"a step another made": func() error {
				if err := db.Model(&model.WorkflowStep{ID: 4}).UpdateColumn("made_for_user_id", pauseLeaver).Error; err != nil {
					return err
				}
				_, err := r.UpdateWorkflowStep(attribution.WithPerson(t.Context(), pauseStays), model.WorkflowStep{ID: 4, WorkflowID: 3, UserID: pauseAccount, Title: "u"},
					func(model.WorkflowStep, []model.WorkflowStep) ([]string, error) { return []string{"Title"}, nil })
				return err
			},
			"a replaced workflow another made": func() error {
				if err := db.Model(&model.WorkflowStep{ID: 10}).UpdateColumn("made_for_user_id", pauseLeaver).Error; err != nil {
					return err
				}
				_, err := r.ReplaceWorkflow(attribution.WithPerson(t.Context(), pauseStays), model.Workflow{ID: 6, UserID: pauseAccount, Name: "y"}, []model.WorkflowStep{{ID: 11, WorkflowID: 6, UserID: pauseAccount, EventID: 2, WorkspaceID: 10, Title: "s"}}, nil)
				return err
			},
			"a new step": func() error {
				_, err := r.CreateWorkflowStep(agent, model.WorkflowStep{ID: 9, WorkflowID: 3, UserID: pauseAccount, EventID: 2, WorkspaceID: 11, Title: "s"}, func([]model.WorkflowStep) error { return nil })
				return err
			},
			"a changed step": func() error {
				_, err := r.UpdateWorkflowStep(agent, model.WorkflowStep{ID: 4, WorkflowID: 3, UserID: pauseAccount, EventID: 2, WorkspaceID: 10, Title: "u"},
					func(model.WorkflowStep, []model.WorkflowStep) ([]string, error) { return []string{"Title"}, nil })
				return err
			},
			"a replaced workflow": func() error {
				_, err := r.ReplaceWorkflow(agent, model.Workflow{ID: 5, UserID: pauseAccount, Name: "x"}, []model.WorkflowStep{{ID: 8, WorkflowID: 5, UserID: pauseAccount, EventID: 2, WorkspaceID: 10, Title: "s"}}, nil)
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

// An archived workspace is only read: what is paused there waits until it is in
// use again.
func TestWhatIsPausedInAnArchivedWorkspaceIsLeft(t *testing.T) {
	pauseDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		mustCreate(t, db, &model.Workspace{ID: 10, UserID: pauseAccount, Name: "in use"}, &model.Workspace{ID: 11, UserID: pauseAccount, Name: "archived", ArchivedAt: &dbT0},
			&model.Task{ID: 1, UserID: pauseAccount, WorkspaceID: 10, Assignee: "agent", Status: "paused"},
			&model.Task{ID: 2, UserID: pauseAccount, WorkspaceID: 11, Assignee: "agent", Status: "paused"})
		check := func(want int64) {
			t.Helper()
			n, err := r.CountPausedTasks(t.Context(), pauseAccount)
			listed, listErr := r.ListPausedTasks(t.Context(), pauseAccount, 10)
			if n != want || int64(len(listed)) != want || err != nil || listErr != nil {
				t.Errorf("%d counted and %d listed, %v, %v, want %d", n, len(listed), err, listErr, want)
			}
		}
		check(1)
		if started, err := r.StartPausedTasks(t.Context(), pauseAccount, pauseStays, []int64{1, 2}, dbT0, dueAsBefore); err != nil || len(started) != 1 {
			t.Errorf("started %d, %v, want 1", len(started), err)
		}
		if got := statuses(t, db); got[1] != "notstarted" || got[2] != "paused" {
			t.Errorf("got %v", got)
		}
		if err := db.Model(&model.Workspace{ID: 11}).Update("archived_at", nil).Error; err != nil {
			t.Fatal(err)
		}
		check(1)
	})
}

// With several agents at work in a workspace, what one makes is work of the
// people whose task that one is on.
func TestAnAgentsWorkIsThePeoplesOfTheTaskItIsOn(t *testing.T) {
	pauseDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		add := func(id, agent, person int64, status string) {
			mustCreate(t, db, &model.Task{ID: id, UpdatedAt: dbT0.Add(time.Duration(id) * time.Hour), UserID: pauseAccount, WorkspaceID: 10, Assignee: "agent", Status: status, AgentID: agent, MadeForUserID: person, ChangedForUserID: person})
		}
		add(1, 7, pauseStays, "ongoing")
		add(2, 8, pauseLeaver, "ongoing")
		add(3, 9, pauseStays, "completed")
		add(4, 0, pauseLeaver, "completed")
		mustCreate(t, db, &model.Task{ID: 5, UserID: pauseAccount, WorkspaceID: 13, Assignee: "agent", Status: "blocked", AgentID: 8, MadeForUserID: pauseLeaver, ChangedForUserID: pauseLeaver})
		// Ids fill 64 bits, and Postgres takes a parameter for the size of what it is compared with.
		const realID = int64(7123456789012345678)
		mustCreate(t, db, &model.Task{ID: 6, UserID: pauseAccount, WorkspaceID: 14, Assignee: "agent", Status: "completed", AgentID: realID, MadeForUserID: pauseStays, ChangedForUserID: pauseStays},
			&model.Task{ID: 7, UserID: pauseAccount, WorkspaceID: 15, Assignee: "agent", Status: "completed", AgentID: realID, MadeForUserID: pauseLeaver, ChangedForUserID: pauseLeaver},
			&model.Task{ID: 8, UserID: pauseAccount, WorkspaceID: 15, Assignee: "agent", Status: "ongoing", AgentID: realID, MadeForUserID: pauseStays, ChangedForUserID: pauseStays},
			&model.Task{ID: 9, UserID: pauseAccount, WorkspaceID: 15, Assignee: "agent", Status: "blocked", AgentID: realID, MadeForUserID: pauseLeaver, ChangedForUserID: pauseLeaver},
			&model.Task{ID: 10, UserID: pauseAccount, WorkspaceID: 15, Assignee: "agent", Status: "ongoing", AgentID: realID, UpdatedAt: dbT0.Add(-time.Hour), MadeForUserID: pauseLeaver, ChangedForUserID: pauseLeaver})
		id := int64(100)
		for name, c := range map[string]struct {
			at   attribution.At
			want int64
		}{
			"the task its session is on":       {attribution.At{WorkspaceID: 10, TaskID: 1}, pauseStays},
			"one it has finished":              {attribution.At{WorkspaceID: 10, TaskID: 4}, pauseLeaver},
			"its own, by its agent":            {attribution.At{WorkspaceID: 10, AgentID: 7}, pauseStays},
			"its own that it finished":         {attribution.At{WorkspaceID: 10, AgentID: 9}, pauseStays},
			"the workspace's, for want of one": {attribution.At{WorkspaceID: 10}, pauseLeaver},
			"a task of another workspace":      {attribution.At{WorkspaceID: 11, TaskID: 1}, 0},
			"the last it had, for want of one": {attribution.At{WorkspaceID: 13}, pauseLeaver},
			"one it has under way since":       {attribution.At{WorkspaceID: 15, TaskID: 7, AgentID: realID}, pauseStays},
			"one under way, not the blocked":   {attribution.At{WorkspaceID: 15, TaskID: 9, AgentID: realID}, pauseStays},
			"the one its session is on of two": {attribution.At{WorkspaceID: 15, TaskID: 10, AgentID: realID}, pauseLeaver},
			"its session's, of agents alike":   {attribution.At{WorkspaceID: 15, TaskID: 7}, pauseLeaver},
			"one it has finished, and no more": {attribution.At{WorkspaceID: 15, TaskID: 7, AgentID: 8}, pauseLeaver},
			"finished, by a real agent's id":   {attribution.At{WorkspaceID: 14, AgentID: realID}, pauseStays},
			"the last, of a real agent's id":   {attribution.At{WorkspaceID: 14}, pauseStays},
			"of an agent that had none":        {attribution.At{WorkspaceID: 13, AgentID: 7}, 0},
			"no agent at all":                  {attribution.At{}, 0},
		} {
			id++
			made, err := r.CreateTask(attribution.WithAt(t.Context(), c.at), model.Task{ID: id, CreatedAt: dbT0.Add(time.Duration(id) * time.Second), UserID: pauseAccount, WorkspaceID: 12, Assignee: "agent", Status: "notstarted"})
			if err != nil || made.MadeForUserID != c.want || made.ChangedForUserID != c.want {
				t.Errorf("%s: work of %d and %d, %v, want %d", name, made.MadeForUserID, made.ChangedForUserID, err, c.want)
			}
		}
	})
}

// Writing in a task, or an agent moving it along, does not make it anybody
// else's; answering what it waits for does.
func TestATaskOnlyMovedAlongStaysTheirs(t *testing.T) {
	pauseDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		mustCreate(t, db,
			&model.Task{ID: 1, UserID: pauseAccount, WorkspaceID: 10, Assignee: "agent", Status: "ongoing", MadeForUserID: pauseStays, ChangedForUserID: pauseStays},
			&model.Task{ID: 2, UserID: pauseAccount, WorkspaceID: 10, Assignee: "agent", Status: "blocked", MadeForUserID: pauseStays, ChangedForUserID: pauseStays},
			&model.Task{ID: 3, UpdatedAt: dbT0.Add(time.Hour), UserID: pauseAccount, WorkspaceID: 10, Assignee: "agent", Status: "ongoing", MadeForUserID: pauseLeaver, ChangedForUserID: pauseLeaver})
		changed := func(id int64) int64 {
			t.Helper()
			var task model.Task
			if err := db.First(&task, id).Error; err != nil {
				t.Fatal(err)
			}
			return task.ChangedForUserID
		}
		theirs, agent := attribution.WithPerson(t.Context(), pauseLeaver), attribution.WithWorkspace(t.Context(), 10)
		for _, c := range []struct {
			what   string
			ctx    context.Context
			task   model.Task
			column string
			want   int64
		}{
			{"a message on a running task", theirs, model.Task{ID: 1}, ResumeIfBlocked, pauseStays},
			{"an agent's own move", agent, model.Task{ID: 1, Status: "blocked"}, "Status", pauseStays},
			{"an answer to a blocked task", theirs, model.Task{ID: 2}, ResumeIfBlocked, pauseLeaver},
		} {
			if _, err := r.UpdateTask(c.ctx, c.task, c.column); err != nil {
				t.Fatalf("%s: %v", c.what, err)
			}
			if got := changed(c.task.ID); got != c.want {
				t.Errorf("%s: changed for %d, want %d", c.what, got, c.want)
			}
		}
		// An agent gives a running task of somebody gone back: it waits.
		if err := db.Transaction(func(tx *gorm.DB) error { _, err := PauseTasksOf(tx, pauseAccount, pauseLeaver, dbT0); return err }); err != nil {
			t.Fatal(err)
		}
		if got, err := r.UpdateTask(agent, model.Task{ID: 3, Status: "notstarted"}, "Status"); err != nil || got.Status != "paused" {
			t.Errorf("given back it is %s, %v, want paused", got.Status, err)
		}
	})
}

func TestATaskFromAPanoDocIsPausedToo(t *testing.T) {
	pauseDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		if err := db.AutoMigrate(&model.PanoDoc{}, &model.PanoDocTask{}); err != nil {
			t.Fatal(err)
		}
		mustCreate(t, db, &model.PanoDoc{ID: 5, UserID: pauseAccount, Title: "Plan", ExpiresAt: dbT0.Add(time.Hour)}, &model.AccountLeaver{UserID: pauseAccount, MemberUserID: pauseLeaver, LeftAt: dbT0})
		got, err := r.CreateTaskLinkingPanoDoc(attribution.WithPerson(t.Context(), pauseLeaver),
			model.Task{ID: 1, UserID: pauseAccount, WorkspaceID: 10, Assignee: "agent", Status: "cron", CronSchedule: "0 9 * * *"}, model.PanoDocTask{DocID: 5, TaskID: 1, UserID: pauseAccount}, dbT0)
		if err != nil || got.Status != "paused" || got.MadeForUserID != pauseLeaver {
			t.Errorf("it is %s and %d's, %v", got.Status, got.MadeForUserID, err)
		}
	})
}

// A trigger and a workflow's step name their people as a task does, and what an
// event makes of one is theirs.
func TestATriggerAndAStepNameTheirPeople(t *testing.T) {
	pauseDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		if err := db.AutoMigrate(&model.EventTrigger{}, &model.Workflow{}, &model.WorkflowStep{}); err != nil {
			t.Fatal(err)
		}
		theirs, others := attribution.WithPerson(t.Context(), pauseLeaver), attribution.WithPerson(t.Context(), pauseStays)
		check := func(what string, made, changed, wantMade, wantChanged int64, err error) {
			t.Helper()
			if err != nil || made != wantMade || changed != wantChanged {
				t.Errorf("%s: %d and %d, %v, want %d and %d", what, made, changed, err, wantMade, wantChanged)
			}
		}
		trigger, err := r.CreateEventTrigger(theirs, model.EventTrigger{ID: 1, UserID: pauseAccount, EventID: 2, WorkspaceID: 10, Title: "t"})
		check("a new trigger", trigger.MadeForUserID, trigger.ChangedForUserID, pauseLeaver, pauseLeaver, err)
		trigger, err = r.UpdateEventTrigger(t.Context(), 1, pauseAccount, model.EventTrigger{Title: "u"}, "Title")
		check("one nobody known changed", trigger.MadeForUserID, trigger.ChangedForUserID, pauseLeaver, pauseLeaver, err)
		trigger, err = r.UpdateEventTrigger(others, 1, pauseAccount, model.EventTrigger{Title: "v"}, "Title")
		check("one another changed", trigger.MadeForUserID, trigger.ChangedForUserID, pauseLeaver, pauseStays, err)

		mustCreate(t, db, &model.Workflow{ID: 3, UserID: pauseAccount, Name: "w"})
		fine := func([]model.WorkflowStep) error { return nil }
		step, err := r.CreateWorkflowStep(theirs, model.WorkflowStep{ID: 4, WorkflowID: 3, UserID: pauseAccount, EventID: 2, WorkspaceID: 10, Title: "s"}, fine)
		check("a new step", step.MadeForUserID, step.ChangedForUserID, pauseLeaver, pauseLeaver, err)
		title := func(model.WorkflowStep, []model.WorkflowStep) ([]string, error) { return []string{"Title"}, nil }
		step.Title = "s2"
		step, err = r.UpdateWorkflowStep(others, step, title)
		check("a step another changed", step.MadeForUserID, step.ChangedForUserID, pauseLeaver, pauseStays, err)
		if _, err := r.ReplaceWorkflow(others, model.Workflow{ID: 3, UserID: pauseAccount, Name: "w"}, []model.WorkflowStep{
			{ID: 5, WorkflowID: 3, UserID: pauseAccount, EventID: 2, WorkspaceID: 10, Title: "s2"}, {ID: 6, WorkflowID: 3, UserID: pauseAccount, EventID: 2, WorkspaceID: 11, Title: "new"},
		}, nil); err != nil {
			t.Fatal(err)
		}
		steps, err := r.ListWorkflowStepsByWorkflow(t.Context(), 3, pauseAccount)
		if err != nil || len(steps) != 2 {
			t.Fatalf("%d steps, %v", len(steps), err)
		}
		for _, s := range steps {
			want := map[int64]int64{5: pauseLeaver, 6: pauseStays}[s.ID]
			check("a replaced step", s.MadeForUserID, s.ChangedForUserID, want, pauseStays, nil)
		}

		mustCreate(t, db, &model.AccountLeaver{UserID: pauseAccount, MemberUserID: pauseLeaver, LeftAt: dbT0})
		// Whoever is still there and saves one that somebody gone made takes it
		// over, or its tasks would be paused for good.
		trigger, err = r.UpdateEventTrigger(theirs, 1, pauseAccount, model.EventTrigger{Title: "w"}, "Title")
		check("a trigger changed for somebody gone", trigger.MadeForUserID, trigger.ChangedForUserID, pauseLeaver, pauseLeaver, err)
		trigger, err = r.UpdateEventTrigger(others, 1, pauseAccount, model.EventTrigger{Title: "x"}, "Title")
		check("a trigger taken over", trigger.MadeForUserID, trigger.ChangedForUserID, pauseStays, pauseStays, err)
		step, err = r.UpdateWorkflowStep(others, model.WorkflowStep{ID: 5, WorkflowID: 3, UserID: pauseAccount, Title: "s3"}, title)
		check("a step taken over", step.MadeForUserID, step.ChangedForUserID, pauseStays, pauseStays, err)
		if err := db.Model(&model.WorkflowStep{}).Where("id IN ?", []int64{5, 6}).Update("made_for_user_id", pauseLeaver).Error; err != nil {
			t.Fatal(err)
		}
		if _, err := r.ReplaceWorkflow(others, model.Workflow{ID: 3, UserID: pauseAccount, Name: "w"}, []model.WorkflowStep{
			{ID: 7, WorkflowID: 3, UserID: pauseAccount, EventID: 2, WorkspaceID: 10, Title: "s3"},
		}, nil); err != nil {
			t.Fatal(err)
		}
		step = model.WorkflowStep{}
		if err := db.First(&step, 7).Error; err != nil {
			t.Fatal(err)
		}
		check("an unchanged step taken over", step.MadeForUserID, step.ChangedForUserID, pauseStays, pauseStays, nil)
		if err := r.CreateTasks(t.Context(), []model.Task{
			{ID: 20, CreatedAt: dbT0, UserID: pauseAccount, WorkspaceID: 10, Assignee: "agent", Status: "notstarted", MadeForUserID: pauseLeaver},
			{ID: 21, CreatedAt: dbT0, UserID: pauseAccount, WorkspaceID: 10, Assignee: "agent", Status: "notstarted", MadeForUserID: pauseStays},
		}); err != nil {
			t.Fatal(err)
		}
		if got := statuses(t, db); got[20] != "paused" || got[21] != "notstarted" {
			t.Errorf("of the tasks of triggers, %v", got)
		}
	})
}

// A task of somebody gone that another opens again is theirs, and so is what
// its agent then makes. One still paused stays as it is until it is started.
func TestATaskOpenedAgainIsTakenOver(t *testing.T) {
	pauseDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		owner := attribution.WithPerson(t.Context(), pauseAccount)
		mustCreate(t, db, &model.AccountLeaver{UserID: pauseAccount, MemberUserID: pauseLeaver, LeftAt: dbT0},
			&model.Task{ID: 1, UserID: pauseAccount, WorkspaceID: 10, Assignee: "agent", Status: "completed", MadeForUserID: pauseLeaver, ChangedForUserID: pauseLeaver},
			&model.Task{ID: 2, UserID: pauseAccount, WorkspaceID: 10, Assignee: "agent", Status: "paused", MadeForUserID: pauseLeaver, ChangedForUserID: pauseLeaver},
			&model.Task{ID: 4, UserID: pauseAccount, WorkspaceID: 10, Assignee: "agent", Status: "completed", MadeForUserID: pauseStays, ChangedForUserID: pauseStays},
			&model.Task{ID: 5, UserID: pauseAccount, WorkspaceID: 10, Assignee: "human", Status: "notstarted", MadeForUserID: pauseLeaver})
		people := func(id int64) [2]int64 {
			t.Helper()
			var row model.Task
			if err := db.First(&row, id).Error; err != nil {
				t.Fatal(err)
			}
			return [2]int64{row.MadeForUserID, row.ChangedForUserID}
		}
		for _, id := range []int64{1, 4} {
			if _, err := r.UpdateTask(owner, model.Task{ID: id, Status: "ongoing"}, "Status"); err != nil {
				t.Fatal(err)
			}
		}
		if got := people(1); got != [2]int64{pauseAccount, pauseAccount} {
			t.Errorf("the task opened again is %v's, want the owner's", got)
		}
		if got := people(4); got != [2]int64{pauseStays, pauseAccount} {
			t.Errorf("the task of somebody still there is %v's", got)
		}
		if _, err := r.CreateTask(attribution.WithAt(t.Context(), attribution.At{WorkspaceID: 10, TaskID: 1}),
			model.Task{ID: 3, UserID: pauseAccount, WorkspaceID: 10, Assignee: "agent", Status: "notstarted"}); err != nil {
			t.Fatal(err)
		}
		// Handed to an agent for somebody gone, it waits like any other of theirs.
		if _, err := r.UpdateTask(attribution.WithAgentPerson(t.Context(), pauseLeaver), model.Task{ID: 5, Assignee: "agent"}, "Assignee"); err != nil {
			t.Fatal(err)
		}
		if got := statuses(t, db); got[3] != "notstarted" || got[2] != "paused" || got[5] != "paused" {
			t.Errorf("got %v", got)
		}
	})
}

// The account's person asks with their own client, unless it is an agent at
// work on a task of the workspace's.
func TestTheOwnersClientWorksForThemUnlessItIsAnAgentAtWork(t *testing.T) {
	pauseDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		mustCreate(t, db, &model.AccountLeaver{UserID: pauseAccount, MemberUserID: pauseLeaver, LeftAt: dbT0},
			&model.Task{ID: 1, UserID: pauseAccount, WorkspaceID: 10, Assignee: "agent", Status: "ongoing", AgentID: 7, MadeForUserID: pauseStays, ChangedForUserID: pauseStays},
			&model.Task{ID: 2, UserID: pauseAccount, WorkspaceID: 10, Assignee: "agent", Status: "completed", AgentID: 8, MadeForUserID: pauseStays, ChangedForUserID: pauseStays},
			&model.Task{ID: 3, UserID: pauseAccount, WorkspaceID: 10, Assignee: "agent", Status: "completed", MadeForUserID: pauseLeaver, ChangedForUserID: pauseLeaver},
			&model.Task{ID: 4, UserID: pauseAccount, WorkspaceID: 10, Assignee: "agent", Status: "completed", MadeForUserID: pauseLeaver, ChangedForUserID: pauseLeaver},
			&model.Task{ID: 5, UserID: pauseAccount, WorkspaceID: 11, Assignee: "agent", Status: "ongoing", ChangedForUserID: pauseStays},
			&model.Task{ID: 6, UserID: pauseAccount, WorkspaceID: 10, Assignee: "agent", Status: "completed", CreatedByUserID: pauseLeaver, MadeForUserID: pauseLeaver})
		own := attribution.WithClientOf(t.Context(), pauseAccount)
		id := int64(100)
		for name, c := range map[string]struct {
			at   attribution.At
			want int64
		}{
			"on a task":               {attribution.At{WorkspaceID: 10, TaskID: 1}, pauseStays},
			"an agent at work on one": {attribution.At{WorkspaceID: 10, AgentID: 7}, pauseStays},
			"an agent done with its":  {attribution.At{WorkspaceID: 10, AgentID: 8}, pauseAccount},
			"on none":                 {attribution.At{WorkspaceID: 10}, pauseAccount},
			"on the whole account":    {attribution.At{}, pauseAccount},
		} {
			id++
			made, err := r.CreateTask(attribution.WithAt(own, c.at), model.Task{ID: id, UserID: pauseAccount, WorkspaceID: 12, Assignee: "agent", Status: "notstarted"})
			if err != nil || made.MadeForUserID != c.want {
				t.Errorf("%s: work of %d, %v, want %d", name, made.MadeForUserID, err, c.want)
			}
		}
		for _, c := range []struct {
			what   string
			ctx    context.Context
			id     int64
			made   int64
			status string
		}{
			{"opened again by the owner's client", attribution.WithWorkspace(own, 11), 3, pauseAccount, "notstarted"},
			{"by an agent on a task nobody is known to have made", attribution.WithAt(attribution.WithWorkspace(t.Context(), 11), attribution.At{WorkspaceID: 11, TaskID: 5}), 6, pauseStays, "notstarted"},
			{"by an agent on no task", attribution.WithWorkspace(t.Context(), 13), 4, pauseLeaver, "paused"},
		} {
			got, err := r.UpdateTask(c.ctx, model.Task{ID: c.id, Status: "notstarted"}, "Status")
			if err != nil || got.MadeForUserID != c.made || got.Status != c.status {
				t.Errorf("%s: %s and %d's, %v, want %s and %d's", c.what, got.Status, got.MadeForUserID, err, c.status, c.made)
			}
		}
	})
}
