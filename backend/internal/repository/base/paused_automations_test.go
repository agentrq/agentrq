// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"testing"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/attribution"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

const (
	autoEvent    = int64(5)
	autoWorkflow = int64(6)
)

func automationDB(t *testing.T, fn func(t *testing.T, db *gorm.DB, r Repository)) {
	t.Helper()
	pauseDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		if err := db.AutoMigrate(&model.Workflow{}, &model.Event{}); err != nil {
			t.Fatal(err)
		}
		mustCreate(t, db, &model.Workflow{ID: autoWorkflow, UserID: pauseAccount, Name: "w"})
		fn(t, db, r)
	})
}

// held is a trigger or step as far as pausing goes.
type held struct {
	CreatedBy, Status string
	MadeFor, Changed  int64
}

func automationsOf(t *testing.T, db *gorm.DB) map[int64]held {
	t.Helper()
	var triggers []model.EventTrigger
	var steps []model.WorkflowStep
	if err := errors.Join(db.Find(&triggers).Error, db.Find(&steps).Error); err != nil {
		t.Fatal(err)
	}
	out := map[int64]held{}
	for _, x := range triggers {
		out[x.ID] = held{x.CreatedBy, x.Status, x.MadeForUserID, x.ChangedForUserID}
	}
	for _, x := range steps {
		out[x.ID] = held{x.CreatedBy, x.Status, x.MadeForUserID, x.ChangedForUserID}
	}
	return out
}

func pausedIDs(t *testing.T, db *gorm.DB) []int64 {
	t.Helper()
	var ids []int64
	for id, h := range automationsOf(t, db) {
		if h.Status == pausedStatus {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

// seedAutomations makes, of each kind, the leaver's, one changed by them, one
// of somebody who stays and one an agent made for nobody known. Triggers are 1
// to 4, steps 11 to 14.
func seedAutomations(t *testing.T, db *gorm.DB) {
	t.Helper()
	for i, who := range []held{
		{CreatedBy: "human", MadeFor: pauseLeaver, Changed: pauseLeaver},
		{CreatedBy: "human", MadeFor: pauseStays, Changed: pauseLeaver},
		{CreatedBy: "human", MadeFor: pauseStays, Changed: pauseStays},
		{CreatedBy: "agent"},
	} {
		id := int64(i + 1)
		mustCreate(t, db,
			&model.EventTrigger{ID: id, CreatedAt: dbT0, UpdatedAt: dbT0, UserID: pauseAccount, EventID: autoEvent, WorkspaceID: 10,
				CreatedBy: who.CreatedBy, MadeForUserID: who.MadeFor, ChangedForUserID: who.Changed},
			&model.WorkflowStep{ID: 10 + id, CreatedAt: dbT0, UpdatedAt: dbT0, UserID: pauseAccount, EventID: autoEvent, WorkflowID: autoWorkflow, WorkspaceID: 10 + id,
				CreatedBy: who.CreatedBy, MadeForUserID: who.MadeFor, ChangedForUserID: who.Changed})
	}
}

func TestTheTriggersAndStepsOfSomebodyWhoLeavesArePaused(t *testing.T) {
	automationDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := t.Context()
		seedAutomations(t, db)
		if n, err := CountTasksToPause(db, pauseAccount, pauseLeaver); n != 4 || err != nil {
			t.Errorf("%d to pause, %v, want 4", n, err)
		}
		if tasks, err := PauseTasksOf(db, pauseAccount, pauseLeaver, dbT0); len(tasks) != 0 || err != nil {
			t.Fatalf("paused the tasks %v, %v, want none", tasks, err)
		}
		if got, want := pausedIDs(t, db), []int64{1, 2, 11, 12}; !slices.Equal(got, want) {
			t.Errorf("paused %v, want %v", got, want)
		}
		if _, err := PauseTasksOf(db, pauseAccount, pauseLeaver, dbT0); err != nil {
			t.Errorf("pausing again: %v", err)
		}
		if n, err := CountTasksToPause(db, pauseAccount, pauseLeaver); n != 0 || err != nil {
			t.Errorf("%d still to pause, %v", n, err)
		}

		// What is paused makes nothing.
		triggers, err := r.SystemListEventTriggersByEventID(ctx, autoEvent)
		if err != nil || len(triggers) != 2 {
			t.Errorf("%d triggers fire, %v, want 2", len(triggers), err)
		}
		steps, err := r.SystemListWorkflowStepsByEvent(ctx, autoWorkflow, autoEvent)
		if err != nil || len(steps) != 2 {
			t.Errorf("%d steps run, %v, want 2", len(steps), err)
		}

		ids := func(a PausedAutomations) (out []int64) {
			for _, x := range a.Triggers {
				out = append(out, x.ID)
			}
			for _, x := range a.Steps {
				out = append(out, x.ID)
			}
			return out
		}
		list, err := r.ListPausedAutomations(ctx, pauseAccount, 10)
		if got := ids(list); err != nil || !slices.Equal(got, []int64{1, 2, 11, 12}) {
			t.Errorf("listed %v, %v", got, err)
		}
		list, err = r.ListPausedAutomations(ctx, pauseAccount, 1)
		if got := ids(list); err != nil || !slices.Equal(got, []int64{1, 11}) {
			t.Errorf("one of each: %v, %v", got, err)
		}
		list, err = r.ListAgentAutomations(ctx, pauseAccount, 10)
		if got := ids(list); err != nil || !slices.Equal(got, []int64{4, 14}) {
			t.Errorf("made by an agent: %v, %v", got, err)
		}
		if n, err := r.CountPausedAutomations(ctx, pauseAccount); n != 4 || err != nil {
			t.Errorf("%d paused, %v, want 4", n, err)
		}
		if n, err := r.CountPausedAutomations(ctx, pauseStays); n != 0 || err != nil {
			t.Errorf("%d paused in another account, %v", n, err)
		}

		if _, _, err := r.StartPausedAutomations(ctx, pauseAccount, pauseLeaver, nil, nil, true, dbT0); !errors.Is(err, ErrTaskPaused) {
			t.Errorf("somebody gone started them: %v", err)
		}
		start := func(account int64, triggerIDs, stepIDs []int64, all bool) ([]int64, []int64) {
			t.Helper()
			tr, st, err := r.StartPausedAutomations(ctx, account, pauseStays, triggerIDs, stepIDs, all, dbT0)
			if err != nil {
				t.Fatal(err)
			}
			return tr, st
		}
		if tr, st := start(pauseStays, []int64{1}, []int64{11}, false); tr != nil || st != nil {
			t.Errorf("another account started %v %v", tr, st)
		}
		// 3 is not paused, and neither list reaches into the other's table.
		if tr, st := start(pauseAccount, []int64{1, 3, 12}, nil, false); !slices.Equal(tr, []int64{1}) || st != nil {
			t.Errorf("started %v %v, want trigger 1", tr, st)
		}
		if got, want := automationsOf(t, db)[1], (held{"human", "", pauseStays, pauseStays}); got != want {
			t.Errorf("started one is %+v, want %+v", got, want)
		}
		if tr, st := start(pauseAccount, nil, nil, true); !slices.Equal(tr, []int64{2}) || !slices.Equal(st, []int64{11, 12}) {
			t.Errorf("all started %v %v", tr, st)
		}
		if got := pausedIDs(t, db); got != nil {
			t.Errorf("still paused: %v", got)
		}
	})
}

func TestAnAgentsScheduleNobodyIsKnownForIsListed(t *testing.T) {
	automationDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		for id, task := range map[int64]model.Task{
			1: {Status: "cron", CreatedBy: "agent"},
			2: {Status: "cron", CreatedBy: "human"},
			3: {Status: "cron", CreatedBy: "agent", MadeForUserID: pauseStays},
			4: {Status: "cron", CreatedBy: "agent", ChangedForUserID: pauseStays},
			5: {Status: "cron", CreatedBy: "agent", CreatedByUserID: pauseStays},
			6: {Status: "notstarted", CreatedBy: "agent"},
			// The scheduler skips an archived workspace's.
			7: {Status: "cron", CreatedBy: "agent", WorkspaceID: 99},
		} {
			task.ID, task.UserID, task.Assignee = id, pauseAccount, "agent"
			task.WorkspaceID = cmp.Or(task.WorkspaceID, int64(10))
			mustCreate(t, db, &task)
		}
		mustCreate(t, db, &model.Workspace{ID: 99, UserID: pauseAccount, ArchivedAt: &dbT0})
		got, err := r.ListAgentSchedules(t.Context(), pauseAccount, 10)
		if err != nil || len(got) != 1 || got[0].ID != 1 {
			t.Errorf("listed %+v, %v, want task 1", got, err)
		}
	})
}

func TestATriggerOrStepNamesWhoMadeAndWhoChangedIt(t *testing.T) {
	automationDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		theirs := attribution.WithPerson(t.Context(), pauseLeaver)
		stays := attribution.WithPerson(t.Context(), pauseStays)
		agent := attribution.WithWorkspace(t.Context(), 10)
		create := func(ctx context.Context, id int64) {
			t.Helper()
			if _, err := r.CreateEventTrigger(ctx, model.EventTrigger{ID: id, UserID: pauseAccount, EventID: autoEvent, WorkspaceID: 10}); err != nil {
				t.Fatal(err)
			}
			if _, err := r.CreateWorkflowStep(ctx, model.WorkflowStep{ID: 10 + id, UserID: pauseAccount, EventID: autoEvent, WorkflowID: autoWorkflow, WorkspaceID: 10},
				func([]model.WorkflowStep) error { return nil }); err != nil {
				t.Fatal(err)
			}
		}
		change := func(ctx context.Context, id int64, title string) {
			t.Helper()
			if _, err := r.UpdateEventTrigger(ctx, id, pauseAccount, model.EventTrigger{Title: title}, "Title"); err != nil {
				t.Fatal(err)
			}
			if _, err := r.UpdateWorkflowStep(ctx, model.WorkflowStep{ID: 10 + id, UserID: pauseAccount, WorkflowID: autoWorkflow, Title: title},
				func(model.WorkflowStep, []model.WorkflowStep) ([]string, error) { return []string{"Title"}, nil }); err != nil {
				t.Fatal(err)
			}
		}
		check := func(what string, id int64, want held) {
			t.Helper()
			for _, at := range []int64{id, 10 + id} {
				if got := automationsOf(t, db)[at]; got != want {
					t.Errorf("%s: %d is %+v, want %+v", what, at, got, want)
				}
			}
		}
		create(theirs, 1)
		check("a person's", 1, held{"human", "", pauseLeaver, pauseLeaver})
		create(agent, 2)
		check("an agent's with no task", 2, held{"agent", "", 0, 0})
		change(stays, 1, "new")
		check("changed by another", 1, held{"human", "", pauseLeaver, pauseStays})
		change(agent, 1, "newer")
		check("changed by an agent with no task", 1, held{"human", "", pauseLeaver, pauseStays})

		if _, err := PauseTasksOf(db, pauseAccount, pauseLeaver, dbT0); err != nil {
			t.Fatal(err)
		}
		check("paused as its maker left", 1, held{"human", pausedStatus, pauseLeaver, pauseStays})
		change(stays, 1, "newest")
		check("stays paused when changed", 1, held{"human", pausedStatus, pauseLeaver, pauseStays})
		// A request of theirs that was under way as they left.
		create(theirs, 3)
		check("made for somebody gone", 3, held{"human", pausedStatus, pauseLeaver, pauseLeaver})
		change(theirs, 2, "theirs now")
		check("changed for somebody gone", 2, held{"agent", pausedStatus, 0, pauseLeaver})
	})
}

func TestSavingAWorkflowAsTextKeepsWhatItsStepsWere(t *testing.T) {
	automationDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		step := func(id, workspace int64, title string) model.WorkflowStep {
			return model.WorkflowStep{ID: id, UserID: pauseAccount, WorkflowID: autoWorkflow, EventID: autoEvent, WorkspaceID: workspace, Title: title, Assignee: "agent"}
		}
		was := func(id, workspace int64, status string, madeFor int64) *model.WorkflowStep {
			s := step(id, workspace, "t")
			s.CreatedBy, s.Status, s.MadeForUserID, s.ChangedForUserID = "human", status, madeFor, madeFor
			return &s
		}
		mustCreate(t, db, was(1, 10, pausedStatus, pauseLeaver), was(2, 11, "", pauseStays), was(3, 12, "", pauseLeaver), was(4, 12, "", pauseStays),
			was(5, 15, pausedStatus, pauseLeaver))
		save := func(ctx context.Context, steps ...model.WorkflowStep) {
			t.Helper()
			if _, err := r.ReplaceWorkflow(ctx, model.Workflow{ID: autoWorkflow, UserID: pauseAccount, Name: "w"}, steps, nil); err != nil {
				t.Fatal(err)
			}
		}
		saver := attribution.WithPerson(t.Context(), pauseAccount)
		// The same, one with another title, two alike, and one of the same words.
		// A paused one with another title stays paused all the same.
		save(saver, step(21, 10, "t"), step(22, 11, "other"), step(23, 12, "t"), step(24, 12, "t"), step(25, 13, "t"), step(26, 15, "other"))
		if got, want := automationsOf(t, db), map[int64]held{
			21: {"human", pausedStatus, pauseLeaver, pauseLeaver},
			22: {"human", "", pauseAccount, pauseAccount},
			23: {"human", "", pauseLeaver, pauseLeaver},
			24: {"human", "", pauseStays, pauseStays},
			// The one on 15 took the place of the paused one there.
			25: {"human", "", pauseAccount, pauseAccount},
			26: {"human", pausedStatus, pauseLeaver, pauseAccount},
		}; !maps.Equal(got, want) {
			t.Errorf("got  %+v\nwant %+v", got, want)
		}

		if _, err := PauseTasksOf(db, pauseAccount, pauseLeaver, dbT0); err != nil {
			t.Fatal(err)
		}
		// Saved by a request of theirs that was under way as they left: what it
		// adds or changes waits, and what it leaves as it was runs.
		save(attribution.WithPerson(t.Context(), pauseLeaver), step(31, 10, "t"), step(32, 11, "other"), step(33, 13, "theirs"), step(34, 14, "t"))
		if got, want := pausedIDs(t, db), []int64{31, 33, 34}; !slices.Equal(got, want) {
			t.Errorf("paused %v, want %v: %+v", got, want, automationsOf(t, db))
		}
	})
}

// A step saved as text while its person leaves is paused all the same.
// A paused step stays paused while it keeps two of its event, its workspace and
// its words, whatever else a save of the text makes of it.
func TestAPausedStepEditedAsTextStaysPaused(t *testing.T) {
	automationDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		step := func(id, event, workspace, emit int64, title string) model.WorkflowStep {
			return model.WorkflowStep{ID: id, UserID: pauseAccount, WorkflowID: autoWorkflow, EventID: event, WorkspaceID: workspace, EmitEventID: emit, Title: title, Assignee: "agent"}
		}
		paused := step(1, autoEvent, 10, 0, "t")
		paused.Status, paused.MadeForUserID, paused.ChangedForUserID = pausedStatus, pauseLeaver, pauseLeaver
		saver := attribution.WithPerson(t.Context(), pauseAccount)
		for _, c := range []struct {
			name  string
			steps []model.WorkflowStep
			want  []int64
		}{
			{"a child added under it", []model.WorkflowStep{step(21, autoEvent, 10, 500, "t"), step(22, 500, 11, 0, "child")}, []int64{21}},
			{"moved to another workspace", []model.WorkflowStep{step(31, autoEvent, 12, 0, "t")}, []int64{31}},
			{"moved under another event", []model.WorkflowStep{step(41, 500, 10, 0, "t")}, []int64{41}},
			{"a second child of the same words", []model.WorkflowStep{step(51, autoEvent, 10, 0, "t"), step(52, autoEvent, 10, 500, "t")}, []int64{51, 52}},
			// The unchanged one is matched first, whatever order they come in.
			{"another before it", []model.WorkflowStep{step(61, autoEvent, 10, 500, "new"), step(62, autoEvent, 10, 0, "t")}, []int64{61, 62}},
			{"another step altogether", []model.WorkflowStep{step(71, 500, 12, 0, "new")}, nil},
		} {
			if err := db.Where("1 = 1").Delete(&model.WorkflowStep{}).Error; err != nil {
				t.Fatal(err)
			}
			was := paused
			mustCreate(t, db, &was)
			if _, err := r.ReplaceWorkflow(saver, model.Workflow{ID: autoWorkflow, UserID: pauseAccount, Name: "w"}, c.steps, nil); err != nil {
				t.Fatal(err)
			}
			if got := pausedIDs(t, db); !slices.Equal(got, c.want) {
				t.Errorf("%s: paused %v, want %v", c.name, got, c.want)
			}
		}
	})
}

func TestAWorkflowSavedWhileAPersonLeavesKeepsNoStepOfTheirsRunning(t *testing.T) {
	automationDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		saver := attribution.WithPerson(t.Context(), pauseAccount)
		step := func(id int64) model.WorkflowStep {
			return model.WorkflowStep{ID: id, UserID: pauseAccount, WorkflowID: autoWorkflow, EventID: autoEvent, WorkspaceID: 10, Title: "t"}
		}
		first := step(1)
		first.MadeForUserID = pauseLeaver
		mustCreate(t, db, &first)
		for round := range int64(10) {
			var wg sync.WaitGroup
			errs := make(chan error, 3)
			for i := range int64(2) {
				wg.Go(func() {
					_, err := r.ReplaceWorkflow(saver, model.Workflow{ID: autoWorkflow, UserID: pauseAccount, Name: "w"}, []model.WorkflowStep{step(100 + round*10 + i)}, nil)
					errs <- err
				})
			}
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
			now := automationsOf(t, db)
			if len(now) != 1 {
				t.Fatalf("round %d: %+v", round, now)
			}
			for id, h := range now {
				if h.Status != pausedStatus || h.MadeFor != pauseLeaver {
					t.Fatalf("round %d: step %d is %+v", round, id, h)
				}
			}
			if err := db.Model(&model.WorkflowStep{}).Where("1 = 1").UpdateColumn("status", "").Error; err != nil {
				t.Fatal(err)
			}
			if err := MemberAdded(db, pauseAccount, pauseLeaver); err != nil {
				t.Fatal(err)
			}
		}
	})
}

// A task a trigger makes is its maker's, and waits if they left meanwhile.
func TestATaskNamedByATriggerOfSomebodyGoneIsPaused(t *testing.T) {
	automationDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		if _, err := PauseTasksOf(db, pauseAccount, pauseLeaver, dbT0); err != nil {
			t.Fatal(err)
		}
		n := int64(0)
		create := func(madeFor int64, status, assignee string) model.Task {
			t.Helper()
			n++
			made, err := r.CreateTask(t.Context(), model.Task{ID: n, UserID: pauseAccount, WorkspaceID: 10, Assignee: assignee, Status: status, MadeForUserID: madeFor, ChangedForUserID: madeFor})
			if err != nil {
				t.Fatal(err)
			}
			return made
		}
		for _, tc := range []struct {
			what, status, assignee, want string
			madeFor                      int64
		}{
			{"a gone person's", "notstarted", "agent", pausedStatus, pauseLeaver},
			{"a gone person's for a person", "notstarted", "human", "notstarted", pauseLeaver},
			{"a member's", "notstarted", "agent", "notstarted", pauseStays},
		} {
			made := create(tc.madeFor, tc.status, tc.assignee)
			if made.Status != tc.want || statuses(t, db)[made.ID] != tc.want || made.MadeForUserID != tc.madeFor {
				t.Errorf("%s: %s, stored %s, %d's", tc.what, made.Status, statuses(t, db)[made.ID], made.MadeForUserID)
			}
		}
	})
}

func TestDeletingAnAccountPausesItsTriggersAndStepsInOthers(t *testing.T) {
	forEachKept(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		mustCreate(t, db, &model.User{ID: pauseLeaver, Email: "l@example.com"}, &model.User{ID: pauseAccount, Email: "a@example.com"})
		seedAutomations(t, db)
		// Somewhere they made a step alone, and nothing else.
		mustCreate(t, db, &model.WorkflowStep{ID: 20, UserID: pauseStays, MadeForUserID: pauseLeaver})
		if err := r.DeleteAccount(t.Context(), pauseLeaver, dbT0); err != nil {
			t.Fatal(err)
		}
		if got, want := pausedIDs(t, db), []int64{1, 2, 11, 12, 20}; !slices.Equal(got, want) {
			t.Errorf("paused %v, want %v", got, want)
		}
	})
}

// Each statement, failed in turn, leaves nothing half done and is told.
func TestAFailureWhileWritingAutomationsChangesNothing(t *testing.T) {
	automationDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		seedAutomations(t, db)
		if err := db.Model(&model.EventTrigger{}).Where("id = 3").UpdateColumn("status", pausedStatus).Error; err != nil {
			t.Fatal(err)
		}
		before := automationsOf(t, db)
		theirs := attribution.WithPerson(t.Context(), pauseLeaver)
		step := model.WorkflowStep{ID: 11, UserID: pauseAccount, WorkflowID: autoWorkflow, Title: "new"}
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
			"counting": func() error { _, err := CountTasksToPause(db, pauseAccount, pauseLeaver); return err },
			"counting the paused": func() error {
				_, err := r.CountPausedAutomations(t.Context(), pauseAccount)
				return err
			},
			"listing": func() error { _, err := r.ListPausedAutomations(t.Context(), pauseAccount, 10); return err },
			"starting": func() error {
				_, _, err := r.StartPausedAutomations(t.Context(), pauseAccount, pauseStays, nil, nil, true, dbT0)
				return err
			},
			"making a trigger": func() error {
				_, err := r.CreateEventTrigger(theirs, model.EventTrigger{ID: 9, UserID: pauseAccount})
				return err
			},
			"making a step": func() error {
				_, err := r.CreateWorkflowStep(theirs, model.WorkflowStep{ID: 19, UserID: pauseAccount, WorkflowID: autoWorkflow},
					func([]model.WorkflowStep) error { return nil })
				return err
			},
			"changing a trigger": func() error {
				_, err := r.UpdateEventTrigger(theirs, 1, pauseAccount, model.EventTrigger{Title: "new"}, "Title")
				return err
			},
			"changing a step": func() error {
				_, err := r.UpdateWorkflowStep(theirs, step, func(model.WorkflowStep, []model.WorkflowStep) ([]string, error) { return []string{"Title"}, nil })
				return err
			},
			"saving as text": func() error {
				_, err := r.ReplaceWorkflow(theirs, model.Workflow{ID: autoWorkflow, UserID: pauseAccount, Name: "w"}, []model.WorkflowStep{{ID: 30, UserID: pauseAccount, WorkflowID: autoWorkflow}}, nil)
				return err
			},
		} {
			// Until a run meets no failure, it has been failed at each step.
			for at := 1; ; at++ {
				n := failNth(db, at)
				err := change()
				cb := db.Callback()
				for _, remove := range []func(string) error{cb.Create().Remove, cb.Query().Remove, cb.Update().Remove, cb.Delete().Remove, cb.Row().Remove} {
					if err := remove("test:nth"); err != nil {
						t.Fatal(err)
					}
				}
				if *n < at {
					if err != nil {
						t.Errorf("%s, unhindered: %v", name, err)
					}
					break
				}
				if !errors.Is(err, errInjected) {
					t.Errorf("%s, failed at %d: %v", name, at, err)
				}
				if got := automationsOf(t, db); !maps.Equal(got, before) {
					t.Fatalf("%s, failed at %d, left %+v, want %+v", name, at, got, before)
				}
			}
			// Back to where each begins.
			if err := errors.Join(db.Where("1 = 1").Delete(&model.EventTrigger{}).Error, db.Where("1 = 1").Delete(&model.WorkflowStep{}).Error,
				db.Where("1 = 1").Delete(&model.AccountLeaver{}).Error); err != nil {
				t.Fatal(err)
			}
			seedAutomations(t, db)
			if err := db.Model(&model.EventTrigger{}).Where("id = 3").UpdateColumn("status", pausedStatus).Error; err != nil {
				t.Fatal(err)
			}
		}
	})
}

func TestWhatSomebodyWhoLeftMayReachIsFound(t *testing.T) {
	automationDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := t.Context()
		if err := db.AutoMigrate(&model.Workspace{}, &model.MergedWorkspace{}, &model.SlackWorkspaceLink{}); err != nil {
			t.Fatal(err)
		}
		left := func(want bool) {
			t.Helper()
			if got, err := r.ListLeavers(ctx, pauseAccount); (len(got) > 0) != want || err != nil || want && !slices.Equal(got, []int64{pauseLeaver}) {
				t.Errorf("leavers %v, %v, want any %v", got, err, want)
			}
		}
		left(false)
		if _, err := PauseTasksOf(db, pauseAccount, pauseLeaver, dbT0); err != nil {
			t.Fatal(err)
		}
		left(true)
		if err := MemberAdded(db, pauseAccount, pauseLeaver); err != nil {
			t.Fatal(err)
		}
		left(false)

		mustCreate(t, db,
			&model.Workspace{ID: 10, UserID: pauseAccount}, &model.Workspace{ID: 11, UserID: pauseAccount}, &model.Workspace{ID: 12, UserID: pauseStays},
			&model.SlackWorkspaceLink{WorkspaceID: 10, SlackChannelID: "C1", SlackChannelName: "ops"},
			&model.SlackWorkspaceLink{WorkspaceID: 11},
			&model.SlackWorkspaceLink{WorkspaceID: 12, SlackChannelID: "C2"})
		links, err := r.ListAccountSlackChannels(ctx, pauseAccount)
		if err != nil || len(links) != 1 || links[0].WorkspaceID != 10 || links[0].SlackChannelName != "ops" {
			t.Errorf("channels %+v, %v, want workspace 10's", links, err)
		}
	})
}

// Each account is told of its own people alone, and names nobody whose account
// is deleted, cleared or not.
func TestLeaversAreTheAccountsOwn(t *testing.T) {
	forEachKept(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		const other, elsewhere = int64(4000), int64(5000)
		mustCreate(t, db, &model.User{ID: pauseLeaver, Email: "l@example.com"}, &model.User{ID: pauseStays, Email: "s@example.com"},
			&model.User{ID: elsewhere, Email: "e@example.com"}, &model.User{ID: pauseAccount, Email: "a@example.com"}, &model.User{ID: other, Email: "o@example.com"})
		for _, left := range [][2]int64{{pauseAccount, pauseLeaver}, {pauseAccount, pauseStays}, {other, pauseLeaver}, {other, elsewhere}} {
			if _, err := PauseTasksOf(db, left[0], left[1], dbT0); err != nil {
				t.Fatal(err)
			}
		}
		check := func(when string, account int64, want ...int64) {
			t.Helper()
			got, err := r.ListLeavers(t.Context(), account)
			slices.Sort(got)
			slices.Sort(want)
			if err != nil || !slices.Equal(got, want) {
				t.Errorf("%s: %d is told of %v, %v, want %v", when, account, got, err, want)
			}
		}
		check("all left", pauseAccount, pauseLeaver, pauseStays)
		check("all left", other, pauseLeaver, elsewhere)
		check("all left", pauseLeaver)
		if err := r.DeleteAccount(t.Context(), pauseLeaver, dbT0); err != nil {
			t.Fatal(err)
		}
		check("deleted, not cleared", pauseAccount, 0, pauseStays)
		check("deleted, not cleared", other, 0, elsewhere)
	})
}
