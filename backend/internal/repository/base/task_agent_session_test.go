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
	"gorm.io/gorm/logger"
)

// A task's agent session is written once and then replaced whole.
func TestSaveTaskAgentSession(t *testing.T) {
	for _, d := range historyDBs(t) {
		t.Run(d.name, func(t *testing.T) {
			ctx := context.Background()
			repo := New(&mockDB{db: d.db})
			seedPlanTask(t, repo)

			first := model.TaskAgentSession{ID: dtTaskID, UpdatedAt: time.Now().UTC(), AgentID: 11, SessionID: "s-1", ModelID: 21, EffortID: 31}
			if err := repo.SaveTaskAgentSession(ctx, first, dtWorkspaceID, dtUserID); err != nil {
				t.Fatal(err)
			}
			second := model.TaskAgentSession{ID: dtTaskID, UpdatedAt: time.Now().UTC(), AgentID: 11, SessionID: "s-2", ModelID: -22, EffortID: 32}
			if err := repo.SaveTaskAgentSession(ctx, second, dtWorkspaceID, dtUserID); err != nil {
				t.Fatal(err)
			}
			got, err := repo.GetTaskAgentSession(ctx, dtTaskID, dtWorkspaceID, dtUserID)
			if err != nil || got.AgentID != 11 || got.SessionID != "s-2" || got.ModelID != -22 || got.EffortID != 32 {
				t.Fatalf("GetTaskAgentSession = %+v, %v; want the second save", got, err)
			}
		})
	}
}

// Only the owner's task, in its own workspace, has a session saved or read.
func TestTaskAgentSession_OtherTasksAreRefused(t *testing.T) {
	for _, d := range historyDBs(t) {
		t.Run(d.name, func(t *testing.T) {
			ctx := context.Background()
			repo := New(&mockDB{db: d.db})
			seedPlanTask(t, repo)
			s := model.TaskAgentSession{ID: dtTaskID, UpdatedAt: time.Now().UTC(), AgentID: 1, SessionID: "s-1"}
			for name, ids := range map[string][2]int64{
				"another workspace": {dtWorkspaceID + 1, dtUserID},
				"another user":      {dtWorkspaceID, dtUserID + 1},
			} {
				if err := repo.SaveTaskAgentSession(ctx, s, ids[0], ids[1]); !errors.Is(err, ErrNotFound) {
					t.Errorf("save from %s: err = %v, want ErrNotFound", name, err)
				}
			}
			if _, err := repo.GetTaskAgentSession(ctx, dtTaskID, dtWorkspaceID, dtUserID); !errors.Is(err, ErrNotFound) {
				t.Fatalf("read after refused saves: err = %v, want ErrNotFound", err)
			}
			if err := repo.SaveTaskAgentSession(ctx, s, dtWorkspaceID, dtUserID); err != nil {
				t.Fatal(err)
			}
			if _, err := repo.GetTaskAgentSession(ctx, dtTaskID, dtWorkspaceID, dtUserID+1); !errors.Is(err, ErrNotFound) {
				t.Errorf("another user's read: err = %v, want ErrNotFound", err)
			}
		})
	}
}

// A task's session goes with its task, and with its task's workspace.
func TestTaskAgentSession_DeletedWithItsTask(t *testing.T) {
	for _, d := range historyDBs(t) {
		t.Run(d.name, func(t *testing.T) {
			ctx := context.Background()
			repo := New(&mockDB{db: d.db})
			seedPlanTask(t, repo)
			if err := repo.SaveTaskAgentSession(ctx, model.TaskAgentSession{ID: dtTaskID, SessionID: "s-1"}, dtWorkspaceID, dtUserID); err != nil {
				t.Fatal(err)
			}
			if err := repo.DeleteTask(ctx, dtWorkspaceID, dtTaskID, dtUserID); err != nil {
				t.Fatal(err)
			}
			var n int64
			if err := d.db.Model(&model.TaskAgentSession{}).Count(&n).Error; err != nil || n != 0 {
				t.Fatalf("after DeleteTask: %d rows, %v; want none", n, err)
			}
		})
	}

	db, repo := forkDB(t)
	ctx := context.Background()
	seedForkTask(t, db, wfParent, 200, "ongoing")
	if err := repo.SaveTaskAgentSession(ctx, model.TaskAgentSession{ID: 200, SessionID: "s-1"}, wfParent, wfUser); err != nil {
		t.Fatal(err)
	}
	if err := repo.DeleteWorkspace(ctx, wfParent, wfUser); err != nil {
		t.Fatal(err)
	}
	var n int64
	if err := db.Model(&model.TaskAgentSession{}).Count(&n).Error; err != nil || n != 0 {
		t.Fatalf("after DeleteWorkspace: %d rows, %v; want none", n, err)
	}
}

// A session that cannot be deleted keeps its task, and its workspace.
func TestTaskAgentSession_DeleteFailureRollsBack(t *testing.T) {
	db, repo := forkDB(t)
	ctx := context.Background()
	seedForkTask(t, db, wfParent, 200, "ongoing")
	if err := db.Callback().Delete().Before("gorm:delete").Register("fail", func(tx *gorm.DB) {
		if tx.Statement.Table == "task_agent_sessions" {
			_ = tx.AddError(errors.New("delete failed"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := repo.DeleteTask(ctx, wfParent, 200, wfUser); err == nil || err.Error() != "delete failed" {
		t.Errorf("DeleteTask = %v, want \"delete failed\"", err)
	}
	if err := repo.DeleteWorkspace(ctx, wfParent, wfUser); err == nil || err.Error() != "delete failed" {
		t.Errorf("DeleteWorkspace = %v, want \"delete failed\"", err)
	}
	if _, err := repo.GetTaskRow(ctx, wfParent, 200, wfUser); err != nil {
		t.Errorf("the task is gone after a failed delete: %v", err)
	}
}

func TestTaskAgentSession_Failures(t *testing.T) {
	db := openHistoryDB(t, sqlite.Open("file::memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	ctx := context.Background()
	repo := New(&mockDB{db: db})
	if err := db.Migrator().DropTable(&model.TaskAgentSession{}); err != nil {
		t.Fatal(err)
	}
	if err := repo.SaveTaskAgentSession(ctx, model.TaskAgentSession{ID: dtTaskID}, dtWorkspaceID, dtUserID); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("save with no table: err = %v, want the database's error", err)
	}
	if _, err := repo.GetTaskAgentSession(ctx, dtTaskID, dtWorkspaceID, dtUserID); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("read with no table: err = %v, want the database's error", err)
	}
	if err := repo.SetTaskAgentTurn(ctx, dtTaskID, dtWorkspaceID, dtUserID, nil); err == nil {
		t.Error("marking a turn with no table: no error, want the database's")
	}
	if _, err := repo.ListCutTaskAgentTurns(ctx, dtWorkspaceID, dtUserID, 1); err == nil {
		t.Error("listing cut turns with no table: no error, want the database's")
	}
	if ok, err := repo.StartTaskAgentCarryOn(ctx, dtTaskID, dtWorkspaceID, dtUserID, 0, time.Now()); err == nil || ok {
		t.Error("counting a carry-on with no table: no error, want the database's")
	}
	if err := repo.RaiseTaskAgentCarryOns(ctx, dtTaskID, dtWorkspaceID, dtUserID, 5); err == nil {
		t.Error("raising the carry-ons with no table: no error, want the database's")
	}
}

// A turn marked started is listed as cut until it is marked ended, for its
// own agent and only while its task is ongoing; saving the session again
// keeps the mark.
func TestTaskAgentTurns(t *testing.T) {
	for _, d := range historyDBs(t) {
		t.Run(d.name, func(t *testing.T) {
			ctx := context.Background()
			repo := New(&mockDB{db: d.db})
			seedPlanTask(t, repo) // ongoing
			assign(t, d.db, "agent")
			s := model.TaskAgentSession{ID: dtTaskID, UpdatedAt: time.Now().UTC(), AgentID: 11, SessionID: "s-1"}
			if err := repo.SaveTaskAgentSession(ctx, s, dtWorkspaceID, dtUserID); err != nil {
				t.Fatal(err)
			}
			cut := func(workspaceID, userID, agentID int64) []int64 {
				t.Helper()
				rows, err := repo.ListCutTaskAgentTurns(ctx, workspaceID, userID, agentID)
				if err != nil {
					t.Fatal(err)
				}
				var ids []int64
				for _, r := range rows {
					ids = append(ids, r.ID)
				}
				return ids
			}
			if ids := cut(dtWorkspaceID, dtUserID, 11); len(ids) != 0 {
				t.Fatalf("cut before any turn: %v, want none", ids)
			}
			now := time.Now().UTC()
			if err := repo.SetTaskAgentTurn(ctx, dtTaskID, dtWorkspaceID, dtUserID+1, &now); err != nil {
				t.Fatal(err)
			}
			if ids := cut(dtWorkspaceID, dtUserID, 11); len(ids) != 0 {
				t.Fatalf("another user marked the turn: %v", ids)
			}
			if err := repo.SetTaskAgentTurn(ctx, dtTaskID, dtWorkspaceID, dtUserID, &now); err != nil {
				t.Fatal(err)
			}
			if err := repo.SaveTaskAgentSession(ctx, s, dtWorkspaceID, dtUserID); err != nil {
				t.Fatal(err)
			}
			if ids := cut(dtWorkspaceID, dtUserID, 11); len(ids) != 1 || ids[0] != dtTaskID {
				t.Fatalf("cut = %v, want the task", ids)
			}
			for name, ids := range map[string][3]int64{
				"another agent":     {dtWorkspaceID, dtUserID, 12},
				"another workspace": {dtWorkspaceID + 1, dtUserID, 11},
				"another user":      {dtWorkspaceID, dtUserID + 1, 11},
			} {
				if got := cut(ids[0], ids[1], ids[2]); len(got) != 0 {
					t.Errorf("%s: cut = %v, want none", name, got)
				}
			}
			if err := d.db.Model(&model.Task{}).Where("id = ?", dtTaskID).Update("status", "completed").Error; err != nil {
				t.Fatal(err)
			}
			if ids := cut(dtWorkspaceID, dtUserID, 11); len(ids) != 0 {
				t.Fatalf("a completed task is carried on: %v", ids)
			}
			if err := d.db.Model(&model.Task{}).Where("id = ?", dtTaskID).Update("status", "ongoing").Error; err != nil {
				t.Fatal(err)
			}
			if err := repo.SetTaskAgentTurn(ctx, dtTaskID, dtWorkspaceID, dtUserID, nil); err != nil {
				t.Fatal(err)
			}
			if ids := cut(dtWorkspaceID, dtUserID, 11); len(ids) != 0 {
				t.Fatalf("an ended turn is still cut: %v", ids)
			}
		})
	}
}

// A task's session is forgotten on its own, and with a fork's finished tasks
// when the fork merges into its parent.
func TestTaskAgentSession_ForgottenOnMoveAndMerge(t *testing.T) {
	db, repo := forkDB(t)
	ctx := context.Background()
	seedForkTask(t, db, wfParent, 200, "ongoing")
	if err := repo.SaveTaskAgentSession(ctx, model.TaskAgentSession{ID: 200, SessionID: "s-1"}, wfParent, wfUser); err != nil {
		t.Fatal(err)
	}
	if err := repo.DeleteTaskAgentSession(ctx, 200); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.GetTaskAgentSession(ctx, 200, wfParent, wfUser); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after DeleteTaskAgentSession: err = %v, want ErrNotFound", err)
	}
}

// The agent that took up a task is recorded only on a task naming none, its
// column NULL on rows from before it existed or zero, and only for its owner.
func TestNameTaskAgent(t *testing.T) {
	for _, d := range historyDBs(t) {
		t.Run(d.name, func(t *testing.T) {
			ctx := context.Background()
			repo := New(&mockDB{db: d.db})
			seedPlanTask(t, repo)
			agentOf := func() int64 {
				t.Helper()
				m, err := repo.GetTaskRow(ctx, dtWorkspaceID, dtTaskID, dtUserID)
				if err != nil {
					t.Fatal(err)
				}
				return m.AgentID
			}
			if err := d.db.Exec("UPDATE tasks SET agent_id = NULL WHERE id = ?", dtTaskID).Error; err != nil {
				t.Fatal(err)
			}
			if err := repo.NameTaskAgent(ctx, dtTaskID, dtWorkspaceID, dtUserID+1, 0, 5); err != nil || agentOf() != 0 {
				t.Fatalf("another user named it: err %v, agent %d", err, agentOf())
			}
			if err := repo.NameTaskAgent(ctx, dtTaskID, dtWorkspaceID, dtUserID, 0, 5); err != nil || agentOf() != 5 {
				t.Fatalf("err %v, agent %d; want 5 on the unnamed task", err, agentOf())
			}
			if err := repo.NameTaskAgent(ctx, dtTaskID, dtWorkspaceID, dtUserID, 0, 6); err != nil || agentOf() != 5 {
				t.Errorf("err %v, agent %d; a task naming an agent keeps it", err, agentOf())
			}
			if err := repo.NameTaskAgent(ctx, dtTaskID, dtWorkspaceID, dtUserID, 7, 6); err != nil || agentOf() != 5 {
				t.Errorf("err %v, agent %d; a task naming another agent than from keeps it", err, agentOf())
			}
			if err := repo.NameTaskAgent(ctx, dtTaskID, dtWorkspaceID, dtUserID, 5, 6); err != nil || agentOf() != 6 {
				t.Errorf("err %v, agent %d; want 6, moved from 5", err, agentOf())
			}
		})
	}
}

// A cut turn's carry-ons are counted one caller at a time, only while it is
// cut and its task ongoing; a new turn, or its end, starts the count again.
func TestTaskAgentCarryOns(t *testing.T) {
	for _, d := range historyDBs(t) {
		t.Run(d.name, func(t *testing.T) {
			ctx := context.Background()
			repo := New(&mockDB{db: d.db})
			seedPlanTask(t, repo) // ongoing
			assign(t, d.db, "agent")
			s := model.TaskAgentSession{ID: dtTaskID, UpdatedAt: time.Now().UTC(), AgentID: 11, SessionID: "s-1"}
			if err := repo.SaveTaskAgentSession(ctx, s, dtWorkspaceID, dtUserID); err != nil {
				t.Fatal(err)
			}
			at := time.Now().UTC().Truncate(time.Millisecond)
			start := func(userID int64, carryOns int, want bool, why string) {
				t.Helper()
				if ok, err := repo.StartTaskAgentCarryOn(ctx, dtTaskID, dtWorkspaceID, userID, carryOns, at); err != nil || ok != want {
					t.Fatalf("%s: %v, %v; want %v", why, ok, err, want)
				}
			}
			status := func(status string) {
				t.Helper()
				if err := d.db.Model(&model.Task{}).Where("id = ?", dtTaskID).Update("status", status).Error; err != nil {
					t.Fatal(err)
				}
			}
			count := func(want int) {
				t.Helper()
				got, err := repo.GetTaskAgentSession(ctx, dtTaskID, dtWorkspaceID, dtUserID)
				if err != nil || got.CarryOns != want || (want > 0) != (got.CarriedOnAt != nil) {
					t.Fatalf("carry-ons = %d, last %v, %v; want %d", got.CarryOns, got.CarriedOnAt, err, want)
				}
			}
			raise := func(atLeast int) {
				t.Helper()
				if err := repo.RaiseTaskAgentCarryOns(ctx, dtTaskID, dtWorkspaceID, dtUserID, atLeast); err != nil {
					t.Fatal(err)
				}
			}
			start(dtUserID, 0, false, "no turn was cut")
			raise(5)
			count(0)
			if err := repo.SetTaskAgentTurn(ctx, dtTaskID, dtWorkspaceID, dtUserID, &at); err != nil {
				t.Fatal(err)
			}
			start(dtUserID+1, 0, false, "another user's task")
			start(dtUserID, 0, true, "the first carry-on")
			start(dtUserID, 0, false, "a second caller that read the same count")
			count(1)
			rows, err := repo.ListCutTaskAgentTurns(ctx, dtWorkspaceID, dtUserID, 11)
			if err != nil || len(rows) != 1 || rows[0].CarryOns != 1 || rows[0].CarriedOnAt == nil || !rows[0].CarriedOnAt.Equal(at) {
				t.Fatalf("cut = %+v, %v; want it still cut, carried on once at %v", rows, err, at)
			}
			raise(5)
			count(5)
			raise(3)
			count(5)
			status("completed")
			start(dtUserID, 5, false, "a task no longer ongoing")
			status("ongoing")
			assign(t, d.db, "human")
			start(dtUserID, 5, false, "a task the person took over")
			if rows, err := repo.ListCutTaskAgentTurns(ctx, dtWorkspaceID, dtUserID, 11); err != nil || len(rows) != 0 {
				t.Fatalf("cut = %+v, %v; want none on the person's own task", rows, err)
			}
			assign(t, d.db, "agent")
			start(dtUserID, 5, true, "the next one")
			if err := repo.SetTaskAgentTurn(ctx, dtTaskID, dtWorkspaceID, dtUserID, &at); err != nil {
				t.Fatal(err)
			}
			count(0)
		})
	}
}

// assign hands the seeded task to the agent or the human.
func assign(t *testing.T, db *gorm.DB, to string) {
	t.Helper()
	if err := db.Model(&model.Task{}).Where("id = ?", dtTaskID).Update("assignee", to).Error; err != nil {
		t.Fatal(err)
	}
}

// A turn is unheard until the agent answers in it, and again for another turn
// or another session.
func TestTaskAgentHeard(t *testing.T) {
	for _, d := range historyDBs(t) {
		t.Run(d.name, func(t *testing.T) {
			ctx := context.Background()
			repo := New(&mockDB{db: d.db})
			seedPlanTask(t, repo)
			now := time.Now().UTC()
			save := func(sessionID string) {
				t.Helper()
				if err := repo.SaveTaskAgentSession(ctx, model.TaskAgentSession{ID: dtTaskID, UpdatedAt: now, AgentID: 11, SessionID: sessionID}, dtWorkspaceID, dtUserID); err != nil {
					t.Fatal(err)
				}
			}
			turn := func(at *time.Time) {
				t.Helper()
				if err := repo.SetTaskAgentTurn(ctx, dtTaskID, dtWorkspaceID, dtUserID, at); err != nil {
					t.Fatal(err)
				}
			}
			hear := func(userID int64) {
				t.Helper()
				if err := repo.SetTaskAgentHeard(ctx, dtTaskID, dtWorkspaceID, userID); err != nil {
					t.Fatal(err)
				}
			}
			heard := func(want bool, why string) {
				t.Helper()
				if got, err := repo.GetTaskAgentSession(ctx, dtTaskID, dtWorkspaceID, dtUserID); err != nil || got.Heard != want {
					t.Fatalf("%s: heard = %v, %v; want %v", why, got.Heard, err, want)
				}
			}
			save("s-1")
			hear(dtUserID)
			heard(false, "no turn runs")
			turn(&now)
			hear(dtUserID + 1)
			heard(false, "another user's task")
			hear(dtUserID)
			heard(true, "the agent answered")
			save("s-1")
			heard(true, "the same session saved again")
			save("s-2")
			heard(false, "another session")
			hear(dtUserID)
			turn(&now)
			heard(false, "another turn")
		})
	}
}
