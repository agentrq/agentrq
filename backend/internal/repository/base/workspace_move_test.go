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

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/tasklatency"
)

// keptByMove are the tables whose rows still name a moved workspace and not
// its new account, and why.
var keptByMove = map[string]string{
	"Session":     "an agent's process on the old account's machine: its row goes when it ends",
	"Skill":       "the account's: only one from before skills were names a workspace",
	"PanoFile":    "its doc's, which stays: it names who added it",
	"PanoComment": "its doc's, which stays: it names who wrote it",
	"ToolCall":    "its task's, which moved: it names no account",
}

const mvTo = rsUser + 1

func allowed(*gorm.DB) error { return nil }

// forEachMoveDB is forEachResetDB, its rows one account's, and a second
// account to move to.
func forEachMoveDB(t *testing.T, fn func(t *testing.T, db *gorm.DB, r Repository)) {
	t.Helper()
	forEachResetDB(t, func(t *testing.T, db *gorm.DB, _ Repository) {
		r := keptByAddOn(t, db)
		mustCreate(t, db, &model.User{ID: rsUser, Email: "a@example.com"}, &model.User{ID: mvTo, Email: "b@example.com"})
		for _, m := range workspaceIDTables {
			if hasAccount(t, db, m) {
				if err := db.Model(freshModel(m)).Where("workspace_id = ?", rsOld).UpdateColumn("user_id", rsUser).Error; err != nil {
					t.Fatal(err)
				}
			}
		}
		fn(t, db, r)
	})
}

func hasAccount(t *testing.T, db *gorm.DB, m any) bool {
	t.Helper()
	s := &gorm.Statement{DB: db}
	if err := s.Parse(m); err != nil {
		t.Fatal(err)
	}
	return s.Schema.LookUpField("user_id") != nil
}

func anyOf(tables []any, m any) bool {
	return slices.ContainsFunc(tables, func(k any) bool { return modelName(k) == modelName(m) })
}

// Every row naming a moved workspace is its new account's, gone, or kept on
// purpose, and another workspace keeps its own. A new table is in one of the
// three groups, or this fails.
func TestMoveWorkspace_EveryRowFollowsOrStaysOnPurpose(t *testing.T) {
	rollups := []any{
		&model.HourlyTaskLatency{}, &model.DailyTaskLatency{}, &model.MonthlyTaskLatency{},
		&model.HourlyTelemetry{}, &model.DailyTelemetry{}, &model.MonthlyTelemetry{},
	}
	forEachMoveDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		seedNaming(t, db, rsOther, 1000)
		asked := false
		got, err := r.MoveWorkspace(context.Background(), rsOld, rsUser, mvTo, func(tx *gorm.DB) error {
			asked = countRows(tx, &model.Workspace{}, "id = ? AND user_id = ?", rsOld, rsUser) == 1
			return nil
		})
		if err != nil || !asked {
			t.Fatalf("moved: %v, the check asked before anything did: %v", err, asked)
		}
		if !slices.Equal(got.WorkspaceIDs, []int64{rsOld, rsFork}) || len(got.SlackLinks) != 1 || got.SlackLinks[0].WorkspaceID != rsOld {
			t.Errorf("answered %+v, want the workspace, its fork and its Slack link", got)
		}
		for id, want := range map[int64]int64{rsOld: mvTo, rsFork: mvTo, rsOther: rsUser} {
			if countRows(db, &model.Workspace{}, "id = ? AND user_id = ?", id, want) != 1 {
				t.Errorf("workspace %d is not %d's", id, want)
			}
		}
		for _, m := range workspaceIDTables {
			name := modelName(m)
			where, want := "workspace_id = ?", int64(1)
			args := []any{rsOld}
			switch {
			case anyOf(leftRows, m):
				want = 0
			case anyOf(movedRows, m), anyOf(rollups, m):
				where, args = where+" AND user_id = ?", append(args, mvTo)
				if countIn(t, db, m, rsOld) != 1 {
					t.Errorf("%s has rows of another account too", name)
				}
			case keptByMove[name] == "":
				t.Errorf("%s names a workspace: a move must take its rows along, delete them, or say in keptByMove why they stay", name)
			}
			if n := countRows(db, freshModel(m), where, args...); n != want {
				t.Errorf("%d rows of %s, want %d", n, name, want)
			}
			if n := countIn(t, db, m, rsOther); n != 1 {
				t.Errorf("%d rows of %s name the other workspace, want its 1", n, name)
			}
		}
	})
}

// What hangs on the tasks follows them, and what joins them to something that
// stays goes.
func TestMoveWorkspace_WhatHangsOnItsTasks(t *testing.T) {
	forEachMoveDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		past := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
		oldNote := model.AgentNoteID(rsUser, "note")
		mustCreate(t, db,
			&model.Task{ID: 500, WorkspaceID: rsFork, UserID: rsUser, UpdatedAt: past, AgentNoteID: oldNote, CreatedByWorkspaceID: rsOther, ParentID: 1,
				TriggerID: 5, EventID: 6, WorkflowID: 7, WorkflowDepth: 2, CompletionTriggerType: 2, Attachments: datatypes.JSON(`[{"id":"flat1"}]`)},
			&model.Task{ID: 600, WorkspaceID: rsOther, UserID: rsUser, AgentNoteID: oldNote, EventID: 6},
			&model.Message{ID: 1, TaskID: 500, UserID: rsUser, ByUserID: rsUser, Attachments: datatypes.JSON(`[{"id":"flat2"}]`)},
			&model.Message{ID: 2, TaskID: 600, UserID: rsUser},
			&model.TaskAgentSession{ID: 500}, &model.TaskAgentSession{ID: 600},
			&model.TaskBlocker{TaskID: 500, BlockerID: 1, UserID: rsUser},
			&model.TaskBlocker{TaskID: 500, BlockerID: 600, UserID: rsUser},
			&model.TaskBlocker{TaskID: 600, BlockerID: 1, UserID: rsUser},
			&model.AgentNote{ID: oldNote, UserID: rsUser, Text: "note"},
			&model.FlatAttachment{ID: "flat1", UserID: rsUser}, &model.FlatAttachment{ID: "flat2", UserID: rsUser}, &model.FlatAttachment{ID: "flat3", UserID: rsUser},
			&model.WorkspaceIDReset{OldID: 81, NewID: 82, UserID: rsUser, ResetAt: past}, &model.WorkspaceIDReset{OldID: 82, NewID: rsOld, UserID: rsUser, ResetAt: past},
			&model.WorkspaceIDReset{OldID: 83, NewID: rsOther, UserID: rsUser, ResetAt: past},
		)
		if _, err := r.MoveWorkspace(context.Background(), rsOld, rsUser, mvTo, allowed); err != nil {
			t.Fatal(err)
		}
		var moved, stayed model.Task
		db.First(&moved, 500)
		db.First(&stayed, 600)
		newNote := model.AgentNoteID(mvTo, "note")
		if moved.UserID != mvTo || moved.AgentNoteID != newNote || moved.CreatedByWorkspaceID != 0 || moved.ParentID != 1 || !moved.UpdatedAt.Equal(past) ||
			moved.TriggerID != 0 || moved.EventID != 0 || moved.WorkflowID != 0 || moved.WorkflowDepth != 0 || moved.CompletionTriggerType != 0 {
			t.Errorf("the task that moved is %+v", moved)
		}
		if stayed.UserID != rsUser || stayed.AgentNoteID != oldNote || stayed.EventID != 6 {
			t.Errorf("the task that stayed is %+v", stayed)
		}
		for what, got := range map[string]int64{
			"the moved message, its writer kept":     countRows(db, &model.Message{}, "id = 1 AND user_id = ? AND by_user_id = ?", mvTo, rsUser),
			"the message that stayed":                countRows(db, &model.Message{}, "id = 2 AND user_id = ?", rsUser),
			"the agent session that stayed":          countRows(db, &model.TaskAgentSession{}, "1 = 1"),
			"the blocker among the moved":            countRows(db, &model.TaskBlocker{}, "1 = 1"),
			"the blocker's account":                  countRows(db, &model.TaskBlocker{}, "task_id = 500 AND blocker_id = 1 AND user_id = ?", mvTo),
			"the old account's note":                 countRows(db, &model.AgentNote{}, "id = ? AND user_id = ?", oldNote, rsUser),
			"the new account's note":                 countRows(db, &model.AgentNote{}, "id = ? AND user_id = ? AND text = 'note'", newNote, mvTo),
			"the older file no task of theirs names": countRows(db, &model.FlatAttachment{}, "user_id = ?", rsUser),
			"the other workspace's id reset":         countRows(db, &model.WorkspaceIDReset{}, "old_id = 83 AND user_id = ?", rsUser),
		} {
			if got != 1 {
				t.Errorf("%s: %d rows, want 1", what, got)
			}
		}
		if n := countRows(db, &model.FlatAttachment{}, "user_id = ?", mvTo); n != 2 {
			t.Errorf("%d older files moved, want 2", n)
		}
		if n := countRows(db, &model.WorkspaceIDReset{}, "user_id = ?", mvTo); n != 2 {
			t.Errorf("%d of the workspace's id resets moved, want both", n)
		}
	})
}

// A workspace that moves back finds what was counted there as it left: the
// rollups are added up, not refused.
func TestMoveWorkspace_AddsUpItsStatistics(t *testing.T) {
	forEachMoveDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		if _, err := r.MoveWorkspace(context.Background(), rsOld, rsUser, mvTo, allowed); err != nil {
			t.Fatal(err)
		}
		one := tasklatency.Stats{}
		one.Add(30)
		for _, table := range []string{hourlyTaskLatencies, dailyTaskLatencies, monthlyTaskLatencies} {
			if err := db.Exec("DELETE FROM " + table).Error; err != nil {
				t.Fatal(err)
			}
			rows := []model.TaskLatencyRollup{}
			for _, user := range []int64{rsUser, mvTo} {
				rows = append(rows, model.TaskLatencyRollup{PeriodStart: 7, UserID: user, WorkspaceID: rsOld, Metric: 1,
					Count: one.Count, Sum: one.Sum, Min: one.Min, Max: one.Max, Histogram: tasklatency.EncodeHist(one.Hist)})
			}
			if err := db.Table(table).Create(&rows).Error; err != nil {
				t.Fatal(err)
			}
		}
		for _, table := range telemetryRollupTables {
			if err := db.Exec("DELETE FROM " + table).Error; err != nil {
				t.Fatal(err)
			}
			for _, user := range []int64{rsUser, mvTo} {
				if err := db.Exec("INSERT INTO "+table+" (period_start, user_id, workspace_id, action, sub_action_id, actor, count) VALUES (7, ?, ?, 1, 0, 0, 2)", user, rsOld).Error; err != nil {
					t.Fatal(err)
				}
			}
		}
		if _, err := r.MoveWorkspace(context.Background(), rsOld, mvTo, rsUser, allowed); err != nil {
			t.Fatal(err)
		}
		for table, want := range map[string]int64{
			hourlyTaskLatencies: 2, dailyTaskLatencies: 2, monthlyTaskLatencies: 2,
			"hourly_telemetries": 4, "daily_telemetries": 4, "monthly_telemetries": 4,
		} {
			var got []struct{ UserID, Count int64 }
			if err := db.Table(table).Select("user_id, count").Where("workspace_id = ?", rsOld).Find(&got).Error; err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 || got[0].UserID != rsUser || got[0].Count != want {
				t.Errorf("%s holds %+v, want one row of %d counted %d", table, got, rsUser, want)
			}
		}
	})
}

// What is refused moves nothing.
func TestMoveWorkspace_Refused(t *testing.T) {
	no := errors.New("not theirs")
	forEachMoveDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		for name, c := range map[string]struct {
			id, from, to int64
			check        AccountCheck
			want         error
		}{
			"another account's":        {rsOld, rsUser + 9, mvTo, allowed, ErrNotFound},
			"one not there":            {rsNew, rsUser, mvTo, allowed, ErrNotFound},
			"to an account not there":  {rsOld, rsUser, rsUser + 9, allowed, ErrNotFound},
			"one the check has not in": {rsOld, rsUser, mvTo, func(*gorm.DB) error { return no }, no},
		} {
			if _, err := r.MoveWorkspace(ctx, c.id, c.from, c.to, c.check); !errors.Is(err, c.want) {
				t.Errorf("%s: %v, want %v", name, err, c.want)
			}
		}
		// A fork's agent counts, a sign-in does not.
		mustCreate(t, db, &model.Session{ID: 900, UserID: rsUser, WorkspaceID: rsFork, Status: "away", Kind: "claude-code"},
			&model.Session{ID: 901, UserID: rsUser, WorkspaceID: rsOld, Status: "running", Kind: model.SessionKindACPLogin})
		if _, err := r.MoveWorkspace(ctx, rsOld, rsUser, mvTo, allowed); !errors.Is(err, ErrAgentRunning) {
			t.Errorf("with an agent running: %v", err)
		}
		if n := countRows(db, &model.Workspace{}, "user_id = ?", mvTo) + countRows(db, &model.Task{}, "user_id = ?", mvTo); n != 0 {
			t.Errorf("%d rows moved by what was refused", n)
		}
		db.Model(&model.Session{}).Where("id = 900").UpdateColumn("status", "exited")
		if _, err := r.MoveWorkspace(ctx, rsOld, rsUser, mvTo, allowed); err != nil {
			t.Errorf("with the agent stopped: %v", err)
		}
	})
}

// The hooks run for the workspace and then each fork, in the change: one that
// fails moves nothing.
func TestMoveWorkspace_Hooks(t *testing.T) {
	rec := &hookRec{fail: "WorkspaceMoved"}
	db, _ := hooked(t, rec)
	r := keptByAddOn(t, db)
	mustCreate(t, db, &model.User{ID: 20, Email: "b@example.com"}, &model.Workspace{ID: 102, UserID: 10, Name: "fork", ForkOfID: 100})
	if _, err := r.MoveWorkspace(context.Background(), 100, 10, 20, allowed); !errors.Is(err, errHook) || countRows(db, &model.Workspace{}, "user_id = 20") != 0 {
		t.Errorf("a hook that fails: %v", err)
	}
	rec.fail = ""
	rec.took()
	if _, err := r.MoveWorkspace(context.Background(), 100, 10, 20, allowed); err != nil {
		t.Fatal(err)
	}
	if got, want := rec.took(), "WorkspaceMoved 100 10 20; WorkspaceMoved 102 10 20; after WorkspaceMoved; after WorkspaceMoved"; got != want {
		t.Errorf("heard %q, want %q", got, want)
	}
}

// Whichever statement fails, the move does, and nothing has moved.
func TestMoveWorkspace_AnyStatementFails(t *testing.T) {
	refused := errors.New("refused")
	forEachMoveDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		note := model.AgentNoteID(rsUser, "note")
		mustCreate(t, db,
			&model.Task{ID: 500, UserID: rsUser, WorkspaceID: rsOld, AgentNoteID: note, Attachments: datatypes.JSON(`[{"id":"flat1"}]`)},
			&model.AgentNote{ID: note, UserID: rsUser, Text: "note"}, &model.FlatAttachment{ID: "flat1", UserID: rsUser},
			&model.WorkspaceIDReset{OldID: 81, NewID: rsOld, UserID: rsUser})
		left := -1
		count := func(tx *gorm.DB) {
			if tx.DryRun {
				return // a subquery, which runs as part of its statement
			}
			if left == 0 {
				_ = tx.AddError(refused)
			}
			left--
		}
		cb := db.Callback()
		if err := errors.Join(
			cb.Query().Before("gorm:query").Register("test:q", count), cb.Update().Before("gorm:update").Register("test:u", count),
			cb.Delete().Before("gorm:delete").Register("test:d", count), cb.Create().Before("gorm:create").Register("test:c", count),
			cb.Raw().Before("gorm:raw").Register("test:r", count),
		); err != nil {
			t.Fatal(err)
		}
		for n := 0; ; n++ {
			left = n
			_, err := r.MoveWorkspace(context.Background(), rsOld, rsUser, mvTo, allowed)
			reached := left < 0
			left = -1
			if err == nil {
				if reached || n < 30 {
					t.Errorf("statement %d failed and the move did not", n)
				}
				return
			}
			if !errors.Is(err, refused) || countRows(db, &model.Workspace{}, "id = ? AND user_id = ?", rsOld, rsUser) != 1 {
				t.Fatalf("statement %d failing: %v", n, err)
			}
		}
	})
}
