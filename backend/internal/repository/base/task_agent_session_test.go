// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/attribution"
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
			if _, err := repo.DeleteTask(ctx, dtWorkspaceID, dtTaskID, dtUserID); err != nil {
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
	if _, err := repo.DeleteWorkspace(ctx, wfParent, wfUser); err != nil {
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
	if _, err := repo.DeleteTask(ctx, wfParent, 200, wfUser); err == nil || err.Error() != "delete failed" {
		t.Errorf("DeleteTask = %v, want \"delete failed\"", err)
	}
	if _, err := repo.DeleteWorkspace(ctx, wfParent, wfUser); err == nil || err.Error() != "delete failed" {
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
	if ok, err := repo.SetTaskAgentTurn(ctx, dtTaskID, dtWorkspaceID, dtUserID, nil); err == nil || ok {
		t.Error("marking a turn with no table: no error, want the database's")
	}
	if _, err := repo.ListCutTaskAgentTurns(ctx, dtWorkspaceID, dtUserID, 1); err == nil {
		t.Error("listing cut turns with no table: no error, want the database's")
	}
	if ok, err := repo.StartTaskAgentCarryOn(ctx, dtTaskID, dtWorkspaceID, dtUserID, time.Now(), 0, time.Now()); err == nil || ok {
		t.Error("counting a carry-on with no table: no error, want the database's")
	}
	if err := repo.RaiseTaskAgentCarryOns(ctx, dtTaskID, dtWorkspaceID, dtUserID, 5); err == nil {
		t.Error("raising the carry-ons with no table: no error, want the database's")
	}
	if ok, err := repo.TakeOverTaskAgentTurn(ctx, dtTaskID, dtWorkspaceID, dtUserID, time.Now(), 0); err == nil || ok {
		t.Error("taking a turn over with no table: no error, want the database's")
	}
	if ok, err := repo.StartTaskAgentQuestion(ctx, dtTaskID, dtWorkspaceID, dtUserID, time.Now()); err == nil || ok {
		t.Fatalf("StartTaskAgentQuestion with no table = %v, %v; want an error", ok, err)
	}
	if ok, err := repo.EndTaskAgentTurn(ctx, dtTaskID, dtWorkspaceID, dtUserID, time.Now(), 0); err == nil || ok {
		t.Error("ending a turn with no table: no error, want the database's")
	}
}

// A running turn is taken over by one caller only, never beside a carry-on,
// and ended only by whoever has it.
func TestTakeOverAndEndTaskAgentTurn(t *testing.T) {
	for _, d := range historyDBs(t) {
		t.Run(d.name, func(t *testing.T) {
			ctx := context.Background()
			repo := New(&mockDB{db: d.db})
			seedPlanTask(t, repo) // ongoing
			seedOpenWorkspace(t, d.db)
			assign(t, d.db, "agent")
			s := model.TaskAgentSession{ID: dtTaskID, UpdatedAt: time.Now().UTC(), AgentID: 11, SessionID: "s-1"}
			if err := repo.SaveTaskAgentSession(ctx, s, dtWorkspaceID, dtUserID); err != nil {
				t.Fatal(err)
			}
			at := time.Now().UTC().Truncate(time.Microsecond)
			if ok, err := repo.SetTaskAgentTurn(ctx, dtTaskID, dtWorkspaceID, dtUserID, &at); err != nil || !ok {
				t.Fatal(err)
			}
			rows, err := repo.ListCutTaskAgentTurns(ctx, dtWorkspaceID, dtUserID, 11)
			if err != nil || len(rows) != 1 || !rows[0].TurnStartedAt.Equal(at) {
				t.Fatalf("marked %+v, %v; want %v", rows, err, at)
			}
			at = rows[0].TurnStartedAt.UTC() // as a server reads it
			take := func(workspaceID, userID int64, at time.Time, carryOns int) bool {
				t.Helper()
				ok, err := repo.TakeOverTaskAgentTurn(ctx, dtTaskID, workspaceID, userID, at, carryOns)
				if err != nil {
					t.Fatal(err)
				}
				return ok
			}
			if take(dtWorkspaceID+1, dtUserID, at, 0) || take(dtWorkspaceID, dtUserID+1, at, 0) || take(dtWorkspaceID, dtUserID, at.Add(time.Second), 0) || take(dtWorkspaceID, dtUserID, at, 1) {
				t.Fatal("a turn that is not the caller's was taken over")
			}
			if !take(dtWorkspaceID, dtUserID, at, 0) || take(dtWorkspaceID, dtUserID, at, 0) {
				t.Fatal("the turn was taken over by nobody, or by two")
			}
			if ok, err := repo.StartTaskAgentCarryOn(ctx, dtTaskID, dtWorkspaceID, dtUserID, at, 0, time.Now().UTC()); err != nil || ok {
				t.Fatalf("carried on beside its take-over: %v, %v", ok, err)
			}
			got, err := repo.GetTaskAgentSession(ctx, dtTaskID, dtWorkspaceID, dtUserID)
			if err != nil || got.CarryOns != 1 || got.CarriedOnAt != nil {
				t.Fatalf("after the take-over: %+v, %v; want it counted and not called a carry-on", got, err)
			}
			end := func(userID int64, carryOns int) bool {
				t.Helper()
				ok, err := repo.EndTaskAgentTurn(ctx, dtTaskID, dtWorkspaceID, userID, at, carryOns)
				if err != nil {
					t.Fatal(err)
				}
				return ok
			}
			if end(dtUserID, 0) || end(dtUserID+1, 1) {
				t.Fatal("a turn was ended by somebody who does not have it")
			}
			if !end(dtUserID, 1) {
				t.Fatal("its holder could not end it")
			}
			if got, err := repo.GetTaskAgentSession(ctx, dtTaskID, dtWorkspaceID, dtUserID); err != nil || got.TurnStartedAt != nil || got.CarryOns != 0 {
				t.Fatalf("after its end: %+v, %v; want no mark", got, err)
			}
		})
	}
}

// A running turn moves on whatever status its agent has set meanwhile, and not
// once somebody else has taken the task from it. Carrying a cut one on is for
// an ongoing task alone.
func TestARunningTurnMovesWhateverItsAgentSet(t *testing.T) {
	type step struct {
		status string
		by     int64 // the workspace whose agent sets it, 0 for a person
	}
	for name, c := range map[string]struct {
		steps    []step
		assignee string
		moves    bool
		cut      bool
	}{
		"ongoing":                                  {assignee: "agent", moves: true, cut: true},
		"completed by its agent":                   {steps: []step{{"completed", dtWorkspaceID}}, assignee: "agent", moves: true},
		"rejected by its agent":                    {steps: []step{{"rejected", dtWorkspaceID}}, assignee: "agent", moves: true},
		"blocked by its agent":                     {steps: []step{{"blocked", dtWorkspaceID}}, assignee: "agent", moves: true},
		"completed again after a person did":       {steps: []step{{"completed", 0}, {"ongoing", 0}, {"completed", dtWorkspaceID}}, assignee: "agent", moves: true},
		"completed by a person":                    {steps: []step{{"completed", 0}}, assignee: "agent"},
		"rejected by a person":                     {steps: []step{{"rejected", 0}}, assignee: "agent"},
		"completed by its agent, then rejected":    {steps: []step{{"completed", dtWorkspaceID}, {"rejected", 0}}, assignee: "agent"},
		"completed by another workspace's agent":   {steps: []step{{"completed", dtWorkspaceID + 1}}, assignee: "agent"},
		"put back to not started":                  {steps: []step{{"notstarted", 0}}, assignee: "agent"},
		"the person's own":                         {assignee: "human"},
		"completed by its agent, the person's own": {steps: []step{{"completed", dtWorkspaceID}}, assignee: "human"},
	} {
		t.Run(name, func(t *testing.T) {
			for _, d := range historyDBs(t) {
				t.Run(d.name, func(t *testing.T) {
					ctx := context.Background()
					repo := New(&mockDB{db: d.db})
					seedPlanTask(t, repo) // ongoing
					seedOpenWorkspace(t, d.db)
					assign(t, d.db, c.assignee)
					if err := repo.SaveTaskAgentSession(ctx, model.TaskAgentSession{ID: dtTaskID, UpdatedAt: time.Now().UTC(), AgentID: 11, SessionID: "s-1"}, dtWorkspaceID, dtUserID); err != nil {
						t.Fatal(err)
					}
					at := time.Now().UTC().Truncate(time.Microsecond)
					if ok, err := repo.SetTaskAgentTurn(ctx, dtTaskID, dtWorkspaceID, dtUserID, &at); err != nil || !ok {
						t.Fatal(err)
					}
					for _, s := range c.steps {
						by := ctx
						if s.by != 0 {
							by = attribution.WithWorkspace(ctx, s.by)
						}
						if _, err := repo.UpdateTask(by, model.Task{ID: dtTaskID, WorkspaceID: dtWorkspaceID, UserID: dtUserID, Status: s.status}, "Status"); err != nil {
							t.Fatal(err)
						}
					}
					movable, err := repo.ListMovableTaskAgentTurns(ctx, dtWorkspaceID, dtUserID, 11)
					if err != nil || (len(movable) == 1) != c.moves {
						t.Errorf("movable = %+v, %v; want it listed: %v", movable, err, c.moves)
					}
					cut, err := repo.ListCutTaskAgentTurns(ctx, dtWorkspaceID, dtUserID, 11)
					if err != nil || (len(cut) == 1) != c.cut {
						t.Errorf("cut = %+v, %v; want it listed: %v", cut, err, c.cut)
					}
					for _, other := range [][2]int64{{dtWorkspaceID + 1, dtUserID}, {dtWorkspaceID, dtUserID + 1}} {
						if rows, err := repo.ListMovableTaskAgentTurns(ctx, other[0], other[1], 11); err != nil || len(rows) != 0 {
							t.Errorf("listed for %v: %+v, %v", other, rows, err)
						}
						if ok, err := repo.TakeOverTaskAgentTurn(ctx, dtTaskID, other[0], other[1], at, 0); err != nil || ok {
							t.Errorf("taken over by %v: %v, %v", other, ok, err)
						}
					}
					if ok, err := repo.TakeOverTaskAgentTurn(ctx, dtTaskID, dtWorkspaceID, dtUserID, at, 0); err != nil || ok != c.moves {
						t.Errorf("taken over: %v, %v; want %v", ok, err, c.moves)
					}
				})
			}
		})
	}
}

// The calls of a turn are those with the agent's own id since it started,
// oldest first.
func TestListTurnToolCalls(t *testing.T) {
	for _, d := range historyDBs(t) {
		t.Run(d.name, func(t *testing.T) {
			ctx := context.Background()
			repo := New(&mockDB{db: d.db})
			seedPlanTask(t, repo)
			at := time.Now().UTC().Truncate(time.Microsecond)
			for _, tc := range []model.ToolCall{
				{ID: 1, CreatedAt: at.Add(-time.Second), CallID: "older"},
				{ID: 2, CreatedAt: at, CallID: "c1", Status: "completed"},
				{ID: 3, CreatedAt: at.Add(time.Second)},
				{ID: 4, CreatedAt: at.Add(time.Second).In(time.FixedZone("west", -8*3600)), CallID: "c1", Status: "running"},
				{ID: 5, CreatedAt: at.Add(-time.Second).In(time.FixedZone("east", 9*3600)), CallID: "older too"},
			} {
				tc.TaskID, tc.WorkspaceID = dtTaskID, dtWorkspaceID
				if _, err := repo.CreateToolCall(ctx, tc, dtUserID); err != nil {
					t.Fatal(err)
				}
			}
			got, err := repo.ListTurnToolCalls(ctx, dtTaskID, dtWorkspaceID, at)
			if err != nil || len(got) != 2 || got[0].ID != 2 || got[1].ID != 4 || got[0].CallID != "c1" {
				t.Fatalf("ListTurnToolCalls = %+v, %v; want rows 2 and 4", got, err)
			}
			if got, err := repo.ListTurnToolCalls(ctx, dtTaskID, dtWorkspaceID+1, at); err != nil || len(got) != 0 {
				t.Fatalf("another workspace read %+v, %v", got, err)
			}
		})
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
			if ok, err := repo.SetTaskAgentTurn(ctx, dtTaskID, dtWorkspaceID, dtUserID+1, &now); err != nil || ok {
				t.Fatal(err)
			}
			if ids := cut(dtWorkspaceID, dtUserID, 11); len(ids) != 0 {
				t.Fatalf("another user marked the turn: %v", ids)
			}
			if ok, err := repo.SetTaskAgentTurn(ctx, dtTaskID, dtWorkspaceID, dtUserID, &now); err != nil || !ok {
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
			if ok, err := repo.SetTaskAgentTurn(ctx, dtTaskID, dtWorkspaceID, dtUserID, nil); err != nil || !ok {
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

// A move forgets the session in the write that moves the task: at no moment
// is the task in the new workspace with the old agent's session, which an
// agent offered it then would be handed. Other writes keep it.
func TestTaskAgentSession_ForgottenAsTheTaskMoves(t *testing.T) {
	db, repo := forkDB(t)
	ctx := context.Background()
	seedForkTask(t, db, wfParent, 200, "ongoing")
	if err := repo.SaveTaskAgentSession(ctx, model.TaskAgentSession{ID: 200, SessionID: "s-1"}, wfParent, wfUser); err != nil {
		t.Fatal(err)
	}
	m, err := repo.GetTaskRow(ctx, wfParent, 200, wfUser)
	if err != nil {
		t.Fatal(err)
	}
	m.Title = "renamed"
	if _, err := repo.UpdateTask(ctx, m, "Title"); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.GetTaskAgentSession(ctx, 200, wfParent, wfUser); err != nil {
		t.Fatalf("after a rename: %v, want the session kept", err)
	}
	m.WorkspaceID = wfParent + 1
	if _, err := repo.UpdateTask(ctx, m, "WorkspaceID"); err != nil {
		t.Fatal(err)
	}
	if got, err := repo.GetTaskAgentSession(ctx, 200, wfParent+1, wfUser); !errors.Is(err, ErrNotFound) {
		t.Fatalf("right after the move: %+v, %v; want ErrNotFound", got, err)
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
			seedOpenWorkspace(t, d.db)
			assign(t, d.db, "agent")
			s := model.TaskAgentSession{ID: dtTaskID, UpdatedAt: time.Now().UTC(), AgentID: 11, SessionID: "s-1"}
			if err := repo.SaveTaskAgentSession(ctx, s, dtWorkspaceID, dtUserID); err != nil {
				t.Fatal(err)
			}
			at := time.Now().UTC().Truncate(time.Millisecond)
			start := func(userID int64, carryOns int, want bool, why string) {
				t.Helper()
				if ok, err := repo.StartTaskAgentCarryOn(ctx, dtTaskID, dtWorkspaceID, userID, at, carryOns, at); err != nil || ok != want {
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
			if ok, err := repo.SetTaskAgentTurn(ctx, dtTaskID, dtWorkspaceID, dtUserID, &at); err != nil || !ok {
				t.Fatal(err)
			}
			start(dtUserID+1, 0, false, "another user's task")
			if ok, err := repo.StartTaskAgentCarryOn(ctx, dtTaskID, dtWorkspaceID, dtUserID, at.Add(-time.Second), 0, at); err != nil || ok {
				t.Fatalf("an earlier turn's carry-on ran on the new one: %v, %v", ok, err)
			}
			archive := func(at any) {
				t.Helper()
				if err := d.db.Model(&model.Workspace{}).Where("id = ?", dtWorkspaceID).Update("archived_at", at).Error; err != nil {
					t.Fatal(err)
				}
			}
			archive(at)
			start(dtUserID, 0, false, "an archived workspace")
			archive(nil)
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
			if ok, err := repo.SetTaskAgentTurn(ctx, dtTaskID, dtWorkspaceID, dtUserID, &at); err != nil || !ok {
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

// Every marked turn of the account's workspace is listed with when it was
// prompted, whatever became of its task; an ended one is not.
func TestListMarkedTaskAgentTurns(t *testing.T) {
	for _, d := range historyDBs(t) {
		t.Run(d.name, func(t *testing.T) {
			ctx := context.Background()
			repo := New(&mockDB{db: d.db})
			seedPlanTask(t, repo)
			assign(t, d.db, "human")
			if err := repo.SaveTaskAgentSession(ctx, model.TaskAgentSession{ID: dtTaskID, UpdatedAt: time.Now().UTC(), AgentID: 11, SessionID: "s-1"}, dtWorkspaceID, dtUserID); err != nil {
				t.Fatal(err)
			}
			at := time.Now().UTC().Add(-time.Minute).Truncate(time.Microsecond)
			if ok, err := repo.SetTaskAgentTurn(ctx, dtTaskID, dtWorkspaceID, dtUserID, &at); err != nil || !ok {
				t.Fatal(err)
			}
			got, err := repo.ListMarkedTaskAgentTurns(ctx, dtWorkspaceID, dtUserID)
			if err != nil || len(got) != 1 || got[0].AgentID != 11 || got[0].PromptedAt == nil || !got[0].PromptedAt.After(at) {
				t.Fatalf("marked = %+v, %v; want the turn, prompted after its message", got, err)
			}
			if got, err := repo.ListMarkedTaskAgentTurns(ctx, dtWorkspaceID, dtUserID+1); err != nil || len(got) != 0 {
				t.Fatalf("another account read %+v, %v", got, err)
			}
			if ok, err := repo.SetTaskAgentTurn(ctx, dtTaskID, dtWorkspaceID, dtUserID, nil); err != nil || !ok {
				t.Fatal(err)
			}
			if got, err := repo.ListMarkedTaskAgentTurns(ctx, dtWorkspaceID, dtUserID); err != nil || len(got) != 0 {
				t.Fatalf("after its end: %+v, %v", got, err)
			}
		})
	}
}

// seedOpenWorkspace makes the task's workspace, not archived.
func seedOpenWorkspace(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := db.AutoMigrate(&model.Workspace{}, &model.MergedWorkspace{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Where("id = ?", dtWorkspaceID).Delete(&model.Workspace{}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Workspace{ID: dtWorkspaceID, UserID: dtUserID, Name: "w"}).Error; err != nil {
		t.Fatal(err)
	}
}

// The server's question about a task left ongoing is one caller's to ask, only
// while no turn is marked, and is known for what it is until its turn ends.
func TestStartTaskAgentQuestion(t *testing.T) {
	for _, d := range historyDBs(t) {
		t.Run(d.name, func(t *testing.T) {
			ctx := context.Background()
			repo := New(&mockDB{db: d.db})
			seedPlanTask(t, repo) // ongoing
			seedOpenWorkspace(t, d.db)
			assign(t, d.db, "agent")
			at := time.Now().UTC().Truncate(time.Microsecond)
			ask := func(workspaceID, userID int64) bool {
				t.Helper()
				ok, err := repo.StartTaskAgentQuestion(ctx, dtTaskID, workspaceID, userID, at)
				if err != nil {
					t.Fatal(err)
				}
				return ok
			}
			if ask(dtWorkspaceID, dtUserID) {
				t.Fatal("asked with no session kept")
			}
			if err := repo.SaveTaskAgentSession(ctx, model.TaskAgentSession{ID: dtTaskID, UpdatedAt: at, AgentID: 11, SessionID: "s-1"}, dtWorkspaceID, dtUserID); err != nil {
				t.Fatal(err)
			}
			set := func(m any, id int64, column string, value any) {
				t.Helper()
				if err := d.db.Model(m).Where("id = ?", id).Update(column, value).Error; err != nil {
					t.Fatal(err)
				}
			}
			if ask(dtWorkspaceID+1, dtUserID) || ask(dtWorkspaceID, dtUserID+1) {
				t.Fatal("somebody else's task was asked about")
			}
			set(&model.Task{}, dtTaskID, "status", "blocked")
			if ask(dtWorkspaceID, dtUserID) {
				t.Fatal("a blocked task was asked about")
			}
			set(&model.Task{}, dtTaskID, "status", "ongoing")
			set(&model.Workspace{}, dtWorkspaceID, "archived_at", at)
			if ask(dtWorkspaceID, dtUserID) {
				t.Fatal("an archived workspace's task was asked about")
			}
			set(&model.Workspace{}, dtWorkspaceID, "archived_at", nil)

			// Several servers at once, on Postgres: SQLite in memory has one
			// connection's database each.
			callers := 1
			if d.name == "postgres" {
				callers = 8
			}
			won, failed := make(chan bool, callers), make(chan error, callers)
			for range callers {
				go func() {
					ok, err := repo.StartTaskAgentQuestion(ctx, dtTaskID, dtWorkspaceID, dtUserID, at)
					failed <- err
					won <- ok
				}()
			}
			n := 0
			for range callers {
				if err := <-failed; err != nil {
					t.Error(err)
				}
				if <-won {
					n++
				}
			}
			if n != 1 {
				t.Fatalf("%d of %d callers ask, want one", n, callers)
			}
			if ask(dtWorkspaceID, dtUserID) {
				t.Fatal("asked into a running turn")
			}

			read := func() model.TaskAgentSession {
				t.Helper()
				got, err := repo.GetTaskAgentSession(ctx, dtTaskID, dtWorkspaceID, dtUserID)
				if err != nil {
					t.Fatal(err)
				}
				return got
			}
			// Taken over, it is still the question.
			if ok, err := repo.TakeOverTaskAgentTurn(ctx, dtTaskID, dtWorkspaceID, dtUserID, at, 0); err != nil || !ok {
				t.Fatalf("not taken over: %v, %v", ok, err)
			}
			if got := read(); !got.Asked || got.TurnStartedAt == nil || !got.TurnStartedAt.Equal(at) || got.CarryOns != 1 {
				t.Fatalf("kept %+v, want the question marked", got)
			}
			if ok, err := repo.EndTaskAgentTurn(ctx, dtTaskID, dtWorkspaceID, dtUserID, at, 1); err != nil || !ok || read().Asked {
				t.Fatalf("ended: %v, %v, still the question: %v", ok, err, read().Asked)
			}
			// Nor is the next turn, one a message starts, taken for it.
			if !ask(dtWorkspaceID, dtUserID) {
				t.Fatal("a later question was not asked")
			}
			if ok, err := repo.SetTaskAgentTurn(ctx, dtTaskID, dtWorkspaceID, dtUserID, &at); err != nil || !ok || read().Asked {
				t.Fatalf("marked: %v, %v, still the question: %v", ok, err, read().Asked)
			}
		})
	}
}
