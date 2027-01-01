// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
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

func asItWas(_ int64, body string) string { return body }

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
		}, asItWas)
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
			case anyOf(leftRows, m), name == "PanoDocTask": // which goes with its task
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
			&model.Task{ID: 600, WorkspaceID: rsOther, UserID: rsUser, Status: "completed", AgentNoteID: oldNote, EventID: 6, Attachments: datatypes.JSON(`[{"id":"flat4"}]`)},
			&model.Message{ID: 1, TaskID: 500, UserID: rsUser, ByUserID: rsUser, Attachments: datatypes.JSON(`[{"id":"flat2"},{"id":"flat4"}]`)},
			&model.Message{ID: 2, TaskID: 600, UserID: rsUser},
			&model.TaskAgentSession{ID: 500}, &model.TaskAgentSession{ID: 600},
			// Each made in the other workspace, before its task was moved.
			&model.PanoDocTask{ID: 9001, DocID: 9, TaskID: 500, WorkspaceID: rsOther, UserID: rsUser}, &model.PanoDocTask{ID: 9002, DocID: 9, TaskID: 600, WorkspaceID: rsFork, UserID: rsUser},
			&model.TaskBlocker{TaskID: 500, BlockerID: 1, UserID: rsUser},
			&model.TaskBlocker{TaskID: 500, BlockerID: 600, UserID: rsUser},
			&model.TaskBlocker{TaskID: 600, BlockerID: 1, UserID: rsUser},
			&model.AgentNote{ID: oldNote, UserID: rsUser, Text: "note"},
			&model.FlatAttachment{ID: "flat1", UserID: rsUser}, &model.FlatAttachment{ID: "flat2", UserID: rsUser}, &model.FlatAttachment{ID: "flat3", UserID: rsUser}, &model.FlatAttachment{ID: "flat4", UserID: rsUser},
			&model.AccountImportFile{ID: 1, UserID: rsUser, TaskID: 500, SourceID: "a"}, &model.AccountImportFile{ID: 2, UserID: rsUser, TaskID: 600, SourceID: "a"},
			&model.WorkspaceIDReset{OldID: 81, NewID: 82, UserID: rsUser, ResetAt: past}, &model.WorkspaceIDReset{OldID: 82, NewID: rsOld, UserID: rsUser, ResetAt: past},
			&model.WorkspaceIDReset{OldID: 83, NewID: rsOther, UserID: rsUser, ResetAt: past},
		)
		if _, err := r.MoveWorkspace(context.Background(), rsOld, rsUser, mvTo, allowed, asItWas); err != nil {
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
			"the doc's link to the task that stayed": countRows(db, &model.PanoDocTask{}, "doc_id = 9"),
			"the agent session that stayed":          countRows(db, &model.TaskAgentSession{}, "1 = 1"),
			"the blocker among the moved":            countRows(db, &model.TaskBlocker{}, "1 = 1"),
			"the blocker's account":                  countRows(db, &model.TaskBlocker{}, "task_id = 500 AND blocker_id = 1 AND user_id = ?", mvTo),
			"the old account's note":                 countRows(db, &model.AgentNote{}, "id = ? AND user_id = ?", oldNote, rsUser),
			"the new account's note":                 countRows(db, &model.AgentNote{}, "id = ? AND user_id = ? AND text = 'note'", newNote, mvTo),
			"the older file no task of theirs names": countRows(db, &model.FlatAttachment{}, "id = 'flat3' AND user_id = ?", rsUser),
			"the older file a task that stays names": countRows(db, &model.FlatAttachment{}, "id = 'flat4' AND user_id = ?", rsUser),
			"the file still on its way":              countRows(db, &model.AccountImportFile{}, "id = 1 AND user_id = ?", mvTo),
			"the one on its way to another task":     countRows(db, &model.AccountImportFile{}, "id = 2 AND user_id = ?", rsUser),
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
		if _, err := r.MoveWorkspace(context.Background(), rsOld, rsUser, mvTo, allowed, asItWas); err != nil {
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
		if _, err := r.MoveWorkspace(context.Background(), rsOld, mvTo, rsUser, allowed, asItWas); err != nil {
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
			if _, err := r.MoveWorkspace(ctx, c.id, c.from, c.to, c.check, asItWas); !errors.Is(err, c.want) {
				t.Errorf("%s: %v, want %v", name, err, c.want)
			}
		}
		// A fork's agent counts, a sign-in does not.
		mustCreate(t, db, &model.Session{ID: 900, UserID: rsUser, WorkspaceID: rsFork, Status: "away", Kind: "claude-code"},
			&model.Session{ID: 901, UserID: rsUser, WorkspaceID: rsOld, Status: "running", Kind: model.SessionKindACPLogin})
		if _, err := r.MoveWorkspace(ctx, rsOld, rsUser, mvTo, allowed, asItWas); !errors.Is(err, ErrAgentRunning) {
			t.Errorf("with an agent running: %v", err)
		}
		if n := countRows(db, &model.Workspace{}, "user_id = ?", mvTo) + countRows(db, &model.Task{}, "user_id = ?", mvTo); n != 0 {
			t.Errorf("%d rows moved by what was refused", n)
		}
		db.Model(&model.Session{}).Where("id = 900").UpdateColumn("status", "exited")
		if _, err := r.MoveWorkspace(ctx, rsOld, rsUser, mvTo, allowed, asItWas); err != nil {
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
	if _, err := r.MoveWorkspace(context.Background(), 100, 10, 20, allowed, asItWas); !errors.Is(err, errHook) || countRows(db, &model.Workspace{}, "user_id = 20") != 0 {
		t.Errorf("a hook that fails: %v", err)
	}
	rec.fail = ""
	rec.took()
	if _, err := r.MoveWorkspace(context.Background(), 100, 10, 20, allowed, asItWas); err != nil {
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
			&model.WorkspaceIDReset{OldID: 81, NewID: rsOld, UserID: rsUser},
			&model.Task{ID: 501, UserID: rsUser, WorkspaceID: rsOld, Status: "ongoing", Assignee: "agent", EventID: 6, Body: "work"},
			&model.Message{ID: 1, TaskID: 501, UserID: rsUser, Metadata: datatypes.JSON(`{"type":"permission_request","status":"pending"}`)})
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
			_, err := r.MoveWorkspace(context.Background(), rsOld, rsUser, mvTo, allowed, func(int64, string) string { return "" })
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

// What the old account's agent was at waits for the new one's: an ongoing task
// starts over, its questions are closed, and it publishes no event that stayed.
// A finished task stays so, without the event too.
func TestMoveWorkspace_ItsTasksStartOver(t *testing.T) {
	card := func(status string) datatypes.JSON {
		return datatypes.JSON(`{"type":"permission_request","status":"` + status + `"}`)
	}
	forEachMoveDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		mustCreate(t, db,
			&model.Task{ID: 500, WorkspaceID: rsFork, UserID: rsUser, Assignee: "agent", Status: "ongoing", EventID: 6, Body: "work, publish"},
			&model.Task{ID: 501, WorkspaceID: rsOld, UserID: rsUser, Assignee: "human", Status: "ongoing", Body: "mine, publish"},
			&model.Task{ID: 502, WorkspaceID: rsOld, UserID: rsUser, Assignee: "agent", Status: "completed", WorkflowID: 7, Body: "done, publish"},
			&model.Task{ID: 503, WorkspaceID: rsOld, UserID: rsUser, Assignee: "agent", Status: "notstarted", WorkflowID: 7, Body: "plain"},
			&model.Task{ID: 600, WorkspaceID: rsOther, UserID: rsUser, Assignee: "agent", Status: "ongoing", EventID: 6, Body: "work, publish"},
			&model.Message{ID: 1, TaskID: 500, UserID: rsUser, Metadata: card("pending")}, &model.Message{ID: 2, TaskID: 502, UserID: rsUser, Metadata: card("allow")},
			&model.Message{ID: 3, TaskID: 600, UserID: rsUser, Metadata: card("pending")},
			&model.ToolCall{ID: 9001, TaskID: 500, WorkspaceID: rsFork, Status: "pending"}, &model.ToolCall{ID: 9002, TaskID: 600, WorkspaceID: rsOther, Status: "pending"},
		)
		strip := func(_ int64, body string) string { return strings.TrimSuffix(body, ", publish") }
		if _, err := r.MoveWorkspace(context.Background(), rsOld, rsUser, mvTo, allowed, strip); err != nil {
			t.Fatal(err)
		}
		for id, want := range map[int64]string{500: "notstarted work", 501: "ongoing mine, publish", 502: "completed done", 503: "notstarted plain", 600: "ongoing work, publish"} {
			var task model.Task
			db.Take(&task, id)
			if got := task.Status + " " + task.Body; got != want {
				t.Errorf("task %d is %q, want %q", id, got, want)
			}
		}
		for what, n := range map[string]int64{
			"its move back to not started": countRows(db, &model.TaskStateTransition{}, "task_id = 500 AND user_id = ? AND to_state = ?", mvTo, model.TaskStateNotStarted),
			"its tool call":                countRows(db, &model.ToolCall{}, "id = 9001 AND status = 'cancelled'"),
			"the other workspace's":        countRows(db, &model.ToolCall{}, "id = 9002 AND status = 'pending'"),
		} {
			if n != 1 {
				t.Errorf("%s: %d rows, want 1", what, n)
			}
		}
		for id, want := range map[int64]string{1: "cancelled", 2: "allow", 3: "pending"} {
			var m model.Message
			db.Take(&m, id)
			var is struct{ Status string }
			if err := json.Unmarshal(m.Metadata, &is); err != nil || is.Status != want {
				t.Errorf("card %d is %q, want %q: %v", id, is.Status, want, err)
			}
		}
	})
}

// A link between two open tasks would be lost, and one of them started before
// its time.
func TestMoveWorkspace_RefusedWhileTasksWaitOnEachOther(t *testing.T) {
	forEachMoveDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		mustCreate(t, db, &model.Task{ID: 500, WorkspaceID: rsFork, UserID: rsUser, Status: "notstarted"}, &model.Task{ID: 501, WorkspaceID: rsOld, UserID: rsUser, Status: "notstarted"},
			&model.Task{ID: 600, WorkspaceID: rsOther, UserID: rsUser, Status: "notstarted"}, &model.TaskBlocker{TaskID: 500, BlockerID: 501, UserID: rsUser})
		move := func() error {
			_, err := r.MoveWorkspace(context.Background(), rsOld, rsUser, mvTo, allowed, asItWas)
			return err
		}
		for _, link := range []model.TaskBlocker{{TaskID: 500, BlockerID: 600, UserID: rsUser}, {TaskID: 600, BlockerID: 501, UserID: rsUser}} {
			mustCreate(t, db, &link)
			if err := move(); !errors.Is(err, ErrTasksWait) {
				t.Errorf("with %d waiting on %d: %v", link.TaskID, link.BlockerID, err)
			}
			db.Where("task_id = ? AND blocker_id = ?", link.TaskID, link.BlockerID).Delete(&model.TaskBlocker{})
		}
		if err := move(); err != nil || countRows(db, &model.TaskBlocker{}, "1 = 1") != 1 {
			t.Errorf("with a link of its own alone: %v", err)
		}
	})
}

// What was read before a move and is written after it is refused, not put in
// the moved workspace under the account it left.
func TestMovedMeanwhile(t *testing.T) {
	forEachMoveDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		mustCreate(t, db, &model.Task{ID: 500, WorkspaceID: rsOld, UserID: rsUser, Status: "cron"}, &model.Task{ID: 600, WorkspaceID: rsOther, UserID: rsUser, Status: "notstarted"},
			&model.Task{ID: 501, WorkspaceID: rsOld, UserID: rsUser, Status: "notstarted"})
		if _, err := r.MoveWorkspace(ctx, rsOld, rsUser, mvTo, allowed, asItWas); err != nil {
			t.Fatal(err)
		}
		for what, write := range map[string]func() error{
			"a new task": func() error {
				_, err := r.CreateTask(ctx, model.Task{ID: 700, WorkspaceID: rsOld, UserID: rsUser, Status: "notstarted"})
				return err
			},
			"a scheduled run": func() error {
				_, err := r.SystemCreateCronRun(ctx, model.Task{ID: 700, WorkspaceID: rsOld, UserID: rsUser, ParentID: 500, Status: "notstarted"})
				return err
			},
			"a task moved into it": func() error {
				_, err := r.UpdateTask(ctx, model.Task{ID: 600, WorkspaceID: rsOld, UserID: rsUser}, "WorkspaceID")
				return err
			},
			"a task that waits on one of it": func() error {
				_, err := r.CreateTask(ctx, model.Task{ID: 700, WorkspaceID: rsOther, UserID: rsUser, Status: "notstarted", BlockerTaskIDs: []int64{501}})
				return err
			},
			"a link to one of it": func() error {
				return r.ChangeTaskBlockers(ctx, model.Task{ID: 600, WorkspaceID: rsOther, UserID: rsUser, Status: "notstarted"}, []int64{501}, nil, 9)
			},
			"a change of its task": func() error {
				_, err := r.UpdateTask(ctx, model.Task{ID: 501, UserID: rsUser, Title: "theirs"}, "Title")
				return err
			},
			"a message": func() error {
				return r.CreateMessage(ctx, model.Message{ID: 700, TaskID: 501, UserID: rsUser, Sender: "agent", Text: "theirs"})
			},
			"a person's message": func() error {
				_, err := r.PostMessage(ctx, model.Message{ID: 700, TaskID: 501, UserID: rsUser}, model.Task{ID: 501, UserID: rsUser, Status: "ongoing"}, "Status")
				return err
			},
			"a preset": func() error {
				_, err := r.CreatePreset(ctx, model.Preset{ID: 700, WorkspaceID: rsOld, UserID: rsUser, Name: "theirs"})
				return err
			},
			"a browser to notify": func() error {
				return r.SavePushSubscription(ctx, model.PushSubscription{ID: 700, WorkspaceID: rsOld, UserID: rsUser, Endpoint: "https://push.example/theirs"})
			},
			"a git sync": func() error {
				return r.SaveWorkspaceGitSync(ctx, model.WorkspaceGitSync{WorkspaceID: rsOld, UserID: rsUser, Repo: "theirs"})
			},
			"a Slack link": func() error {
				_, err := r.ClaimSlackWorkspaceLink(ctx, model.SlackWorkspaceLink{WorkspaceID: rsOld, OwnerID: rsUser, TeamID: "T9", SlackChannelID: "C9"})
				return err
			},
			"an agent": func() error {
				_, err := r.CreateSession(ctx, model.Session{ID: 700, WorkspaceID: rsOld, UserID: rsUser, Status: "starting"}, false)
				return err
			},
		} {
			if err := write(); !errors.Is(err, ErrNotFound) {
				t.Errorf("%s: %v, want ErrNotFound", what, err)
			}
		}
		if n := countRows(db, &model.Task{}, "workspace_id = ? AND user_id = ?", rsOld, rsUser) + countRows(db, &model.Session{}, "id = 700") + countRows(db, &model.Task{}, "id = 700 OR title = 'theirs'") +
			countRows(db, &model.Message{}, "id = 700") + countRows(db, &model.Preset{}, "id = 700") + countRows(db, &model.PushSubscription{}, "id = 700") +
			countRows(db, &model.WorkspaceGitSync{}, "repo = 'theirs'") + countRows(db, &model.SlackWorkspaceLink{}, "team_id = 'T9'") + countRows(db, &model.TaskBlocker{}, "blocker_id = 501"); n != 0 {
			t.Errorf("%d rows were written", n)
		}
		if _, err := r.CreateTask(ctx, model.Task{ID: 701, WorkspaceID: rsOld, UserID: mvTo, Status: "notstarted"}); err != nil {
			t.Errorf("a new task of its account's: %v", err)
		}
		down := errors.New("database unavailable")
		if err := db.Callback().Query().Before("gorm:query").Register("test:down", func(tx *gorm.DB) { _ = tx.AddError(down) }); err != nil {
			t.Fatal(err)
		}
		if err := ownedStill(db, mvTo, rsOld); !errors.Is(err, down) {
			t.Errorf("whose it is not read: %v", err)
		}
	})
}

// A finished task that just came with its workspace is kept as long as one
// finished now.
func TestMoveWorkspace_KeepsItsFinishedTasks(t *testing.T) {
	forEachMoveDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx, now := context.Background(), time.Now()
		mustCreate(t, db, &model.Task{ID: 500, WorkspaceID: rsOld, UserID: rsUser, Status: "completed"},
			&model.FlatAttachment{ID: "flat1", UserID: rsUser}) // which no task of its names
		db.Model(&model.Task{}).Where("id = 500").UpdateColumn("updated_at", now.AddDate(-1, 0, 0))
		if _, err := r.MoveWorkspace(ctx, rsOld, rsUser, mvTo, allowed, asItWas); err != nil {
			t.Fatal(err)
		}
		listed := func(before time.Time) bool {
			var ids []int64
			if err := finishedTasks(db, mvTo, before).Pluck("tasks.id", &ids).Error; err != nil {
				t.Fatal(err)
			}
			return slices.Contains(ids, 500)
		}
		held := func(before time.Time) error {
			return db.Transaction(func(tx *gorm.DB) error { return heldFinishedTask(tx, rsOld, 500, mvTo, before) })
		}
		if before := now.Add(-time.Hour); listed(before) || !errors.Is(held(before), ErrNotFound) {
			t.Error("a task that came an hour ago at most is taken for one left alone since")
		}
		if before := now.Add(time.Hour); !listed(before) || held(before) != nil {
			t.Error("the task is never cleaned up again")
		}
	})
}

// A schedule and a run that a move left in two accounts name one file: neither
// account's end takes it from the other, and a deletion in one finds the other.
func TestMoveWorkspace_AFileOfTwoAccounts(t *testing.T) {
	forEachMoveDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		shared := datatypes.JSON(`[{"id":"both"}]`)
		mustCreate(t, db,
			&model.Task{ID: 500, WorkspaceID: rsOther, UserID: rsUser, Status: "cron", Attachments: shared},
			&model.Task{ID: 501, WorkspaceID: rsOld, UserID: rsUser, ParentID: 500, Status: "completed", Attachments: shared},
			&model.Task{ID: 502, WorkspaceID: rsOld, UserID: rsUser, ParentID: 499, Status: "completed", Attachments: datatypes.JSON(`[{"id":"stranded"}]`)},
			&model.Message{ID: 1, TaskID: 501, UserID: rsUser, Attachments: datatypes.JSON(`[{"id":"own"}]`)})
		stranded := func(userID int64) int {
			files, err := r.ListStrandedRunFiles(ctx, userID)
			if err != nil {
				t.Fatal(err)
			}
			return len(files)
		}
		if stranded(rsUser) != 1 || stranded(mvTo) != 0 {
			t.Error("another account's runs are read with no workspace moved")
		}
		if _, err := r.MoveWorkspace(ctx, rsOld, rsUser, mvTo, allowed, asItWas); err != nil {
			t.Fatal(err)
		}
		if stranded(rsUser) != 1 || stranded(mvTo) != 1 {
			t.Error("a run that moved does not keep its file")
		}
		for userID, own := range map[int64]bool{rsUser: false, mvTo: true} {
			keys, _, err := accountFiles(db, userID, nil)
			if err != nil {
				t.Fatal(err)
			}
			all := strings.Join(keys[model.FileStoreAttachments], " ")
			if strings.Contains(all, "both") || strings.Contains(all, "own") != own {
				t.Errorf("the end of %d removes %q", userID, all)
			}
		}
		db.Delete(&model.Message{}, 1)
		db.Delete(&model.Task{}, 501)
		if keys, _, err := accountFiles(db, rsUser, nil); err != nil || !strings.Contains(strings.Join(keys[model.FileStoreAttachments], " "), "both") {
			t.Errorf("the last to name the file does not take it: %v, %v", keys, err)
		}
	})
}
