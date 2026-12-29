// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agenttask

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/golang/mock/gomock"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/controller/taskagent"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/kv"
	mock_repository "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
)

// newAgentSessionStore is a store over a mock repository, whose names are
// filed by a real taskagent controller over the same mock.
func newAgentSessionStore(t *testing.T) (Sessions, *mock_repository.MockRepository, taskagent.Controller) {
	t.Helper()
	e := newEnv(t, model.Workspace{})
	names := taskagent.New(taskagent.Params{Repository: e.repo, KV: kv.New(), Interval: time.Hour})
	e.c.Names = names
	return e.c.Sessions(), e.repo, names
}

// A session is saved as IDs, and read back with its model and level named.
func TestAgentSessionStoreSaveAndGet(t *testing.T) {
	s, repo, names := newAgentSessionStore(t)
	ctx := context.Background()
	var saved model.TaskAgentSession
	repo.EXPECT().SaveTaskAgentSession(ctx, gomock.Any(), memParent, memUser).DoAndReturn(
		func(_ context.Context, m model.TaskAgentSession, _, _ int64) error {
			saved = m
			return nil
		})
	if err := s.Save(ctx, 101, agentlink.Session{Agent: "claude-acp", SessionID: "s-1", Model: "opus", Effort: "high"}); err != nil {
		t.Fatal(err)
	}
	named := names.Register(ctx, entity.TaskAgent{Name: "claude-acp", Model: "opus"})
	if saved.ID != 101 || saved.SessionID != "s-1" || saved.AgentID != named.ID || saved.ModelID != named.ModelID ||
		saved.EffortID != names.RegisterEffort(ctx, "high") || time.Since(saved.UpdatedAt) > time.Minute {
		t.Fatalf("saved %+v, want task 101's session as IDs, stamped now", saved)
	}

	repo.EXPECT().GetTaskAgentSession(ctx, int64(101), memParent, memUser).Return(saved, nil).Times(2)
	got, ok, _ := s.Get(ctx, 101, "claude-acp")
	if want := (agentlink.Session{Agent: "claude-acp", SessionID: "s-1", Model: "opus", Effort: "high"}); !ok || got != want {
		t.Fatalf("Get = %+v, %v; want %+v", got, ok, want)
	}
	if _, ok, err := s.Get(ctx, 101, "gemini"); ok || err != nil {
		t.Fatal("another agent was handed the session")
	}
}

// A model or level whose name cannot be read leaves it empty: the session is
// still taken up.
func TestAgentSessionStoreGetWithoutNames(t *testing.T) {
	s, repo, names := newAgentSessionStore(t)
	ctx := context.Background()
	repo.EXPECT().GetTaskAgentSession(ctx, int64(101), memParent, memUser).Return(
		model.TaskAgentSession{ID: 101, AgentID: names.AgentID("claude-acp"), SessionID: "s-1", ModelID: 7, EffortID: 8}, nil)
	repo.EXPECT().ListAgentModels(ctx, []int64{7}).Return(nil, errors.New("database unavailable"))
	repo.EXPECT().ListAgentEfforts(ctx, []int64{8}).Return(nil, errors.New("database unavailable"))
	got, ok, _ := s.Get(ctx, 101, "claude-acp")
	if want := (agentlink.Session{Agent: "claude-acp", SessionID: "s-1"}); !ok || got != want {
		t.Fatalf("Get = %+v, %v; want %+v", got, ok, want)
	}
}

// No session is none; one that cannot be read is an error, never "none".
func TestAgentSessionStoreGetMisses(t *testing.T) {
	s, repo, _ := newAgentSessionStore(t)
	ctx := context.Background()
	repo.EXPECT().GetTaskAgentSession(ctx, int64(101), memParent, memUser).Return(model.TaskAgentSession{}, base.ErrNotFound)
	repo.EXPECT().GetTaskAgentSession(ctx, int64(102), memParent, memUser).Return(model.TaskAgentSession{}, errors.New("database unavailable"))
	for id, unread := range map[int64]bool{101: false, 102: true} {
		if _, ok, err := s.Get(ctx, id, "claude-acp"); ok || (err != nil) != unread {
			t.Errorf("task %d: found %v, %v; want none, and an error only for the one not read", id, ok, err)
		}
	}
}

// A turn is marked with the time it started, and ended with none; cut turns
// are asked for by the agent's ID.
func TestAgentSessionStoreTurns(t *testing.T) {
	s, repo, names := newAgentSessionStore(t)
	ctx := context.Background()
	repo.EXPECT().SetTaskAgentTurn(ctx, int64(101), memParent, memUser, gomock.Any()).DoAndReturn(
		func(_ context.Context, _, _, _ int64, at *time.Time) (bool, error) {
			if at == nil || time.Since(*at) > time.Minute {
				t.Errorf("started at %v, want now", at)
			}
			return true, nil
		})
	repo.EXPECT().SetTaskAgentTurn(ctx, int64(101), memParent, memUser, (*time.Time)(nil)).Return(false, nil)
	if ok, err := s.SetTurn(ctx, 101, time.Now()); err != nil || !ok {
		t.Fatal(err)
	}
	if ok, err := s.SetTurn(ctx, 101, time.Time{}); err != nil || ok {
		t.Fatal(err)
	}
	at := time.Now().UTC()
	repo.EXPECT().ListCutTaskAgentTurns(ctx, memParent, memUser, names.AgentID("claude-acp")).Return([]model.TaskAgentSession{{ID: 101, TurnStartedAt: &at}, {ID: 102, TurnStartedAt: &at, CarryOns: 2, CarriedOnAt: &at}}, nil)
	cut, err := s.CutTurns(ctx, "claude-acp")
	if want := []agentlink.CutTurn{{TaskID: 101, StartedAt: at}, {TaskID: 102, StartedAt: at, CarryOns: 2, CarriedOnAt: at}}; err != nil || !slices.Equal(cut, want) {
		t.Fatalf("CutTurns = %v, %v; want %v", cut, err, want)
	}
	repo.EXPECT().ListMovableTaskAgentTurns(ctx, memParent, memUser, names.AgentID("claude-acp")).Return([]model.TaskAgentSession{{ID: 103, TurnStartedAt: &at}}, nil)
	if got, err := s.MovableTurns(ctx, "claude-acp"); err != nil || !slices.Equal(got, []agentlink.CutTurn{{TaskID: 103, StartedAt: at}}) {
		t.Fatalf("MovableTurns = %v, %v", got, err)
	}
	repo.EXPECT().StartTaskAgentCarryOn(ctx, int64(102), memParent, memUser, at, 2, at).Return(true, nil)
	if ok, err := s.StartCarryOn(ctx, cut[1], at); err != nil || !ok {
		t.Fatalf("StartCarryOn = %v, %v; want it counted", ok, err)
	}
	repo.EXPECT().RaiseTaskAgentCarryOns(ctx, int64(102), memParent, memUser, 5).Return(nil)
	if err := s.RaiseCarryOns(ctx, 102, 5); err != nil {
		t.Fatal(err)
	}
}

// A task's choice is read for the agent it was made for, its model and level
// named; for any other agent, a task with none, or one not found, there is none.
func TestAgentSessionStoreChoice(t *testing.T) {
	s, repo, names := newAgentSessionStore(t)
	ctx := context.Background()
	named := names.Register(ctx, entity.TaskAgent{Name: "claude-acp", Model: "opus"})
	chosen := model.Task{ID: 101, AgentID: named.ID, AgentModelID: named.ModelID, AgentEffortID: names.RegisterEffort(ctx, "high"), AgentModeID: names.RegisterMode(ctx, "plan")}
	repo.EXPECT().GetTaskRow(ctx, memParent, int64(101), memUser).Return(chosen, nil).Times(2)
	got, ok := s.Choice(ctx, 101, "claude-acp")
	if want := (agentlink.Choice{Model: "opus", Effort: "high", Mode: "plan"}); !ok || got != want {
		t.Fatalf("Choice = %+v, %v; want %+v", got, ok, want)
	}
	if _, ok := s.Choice(ctx, 101, "gemini"); ok {
		t.Fatal("another agent was handed the choice")
	}

	repo.EXPECT().GetTaskRow(ctx, memParent, int64(102), memUser).Return(model.Task{ID: 102}, nil)
	repo.EXPECT().GetTaskRow(ctx, memParent, int64(103), memUser).Return(model.Task{}, base.ErrNotFound)
	repo.EXPECT().GetTaskRow(ctx, memParent, int64(104), memUser).Return(model.Task{}, errors.New("database unavailable"))
	for _, id := range []int64{102, 103, 104} {
		if _, ok := s.Choice(ctx, id, ""); ok {
			t.Errorf("task %d: found a choice, want none", id)
		}
	}
}

// A model or level whose name cannot be read leaves it empty: the agent is
// still the task's choice.
func TestAgentSessionStoreChoiceWithoutNames(t *testing.T) {
	s, repo, names := newAgentSessionStore(t)
	ctx := context.Background()
	repo.EXPECT().GetTaskRow(ctx, memParent, int64(101), memUser).Return(
		model.Task{ID: 101, AgentID: names.AgentID("claude-acp"), AgentModelID: 7, AgentEffortID: 8, AgentModeID: 9}, nil)
	repo.EXPECT().ListAgentModels(ctx, []int64{7}).Return(nil, errors.New("database unavailable"))
	repo.EXPECT().ListAgentEfforts(ctx, []int64{8}).Return(nil, errors.New("database unavailable"))
	repo.EXPECT().ListAgentModes(ctx, []int64{9}).Return(nil, errors.New("database unavailable"))
	if got, ok := s.Choice(ctx, 101, "claude-acp"); !ok || got != (agentlink.Choice{}) {
		t.Fatalf("Choice = %+v, %v; want the agent's, unnamed", got, ok)
	}
}

// A task names its agent by the id the agent's name is filed under, and the
// agent that took one up is filed and recorded the same way.
func TestAgentSessionStoreNamesATasksAgent(t *testing.T) {
	s, repo, names := newAgentSessionStore(t)
	ctx := context.Background()
	want := names.Register(ctx, entity.TaskAgent{Name: "codex"}).ID
	if got := s.AgentID("codex"); got != want || got == 0 {
		t.Fatalf("AgentID = %d, want %d", got, want)
	}
	repo.EXPECT().NameTaskAgent(ctx, int64(101), memParent, memUser, int64(0), want).Return(nil)
	if err := s.NameTaskAgent(ctx, 101, 0, "codex"); err != nil {
		t.Fatal(err)
	}
}

// The turn marked on a task is read, taken over, ended and has its calls
// listed for the workspace and account the store is for, and no other.
func TestAgentSessionStoreRunningTurn(t *testing.T) {
	s, repo, _ := newAgentSessionStore(t)
	ctx := context.Background()
	at := time.Now().UTC()
	want := agentlink.CutTurn{TaskID: 101, StartedAt: at, CarryOns: 1}
	repo.EXPECT().GetTaskAgentSession(ctx, int64(101), memParent, memUser).Return(model.TaskAgentSession{ID: 101, TurnStartedAt: &at, CarryOns: 1}, nil)
	if got, marked, err := s.Turn(ctx, 101); err != nil || !marked || got != want {
		t.Fatalf("Turn = %+v, %v, %v; want %+v", got, marked, err, want)
	}
	for _, c := range []struct{ rowErr, want error }{{nil, nil}, {base.ErrNotFound, nil}, {errors.New("database unavailable"), errors.New("database unavailable")}} {
		repo.EXPECT().GetTaskAgentSession(ctx, int64(102), memParent, memUser).Return(model.TaskAgentSession{}, c.rowErr)
		if _, marked, err := s.Turn(ctx, 102); marked || (err == nil) != (c.want == nil) {
			t.Errorf("row error %v: marked %v, %v; want no turn", c.rowErr, marked, err)
		}
	}
	prompted := at.Add(time.Second)
	repo.EXPECT().ListMarkedTaskAgentTurns(ctx, memParent, memUser).Return([]model.TaskAgentSession{{ID: 101, AgentID: 5, TurnStartedAt: &at, PromptedAt: &prompted}}, nil)
	marked, err := s.MarkedTurns(ctx)
	if err != nil || len(marked) != 1 || marked[0] != (agentlink.MarkedTurn{AgentID: 5, Turn: agentlink.CutTurn{TaskID: 101, StartedAt: at, PromptedAt: prompted}}) {
		t.Fatalf("MarkedTurns = %+v, %v", marked, err)
	}
	repo.EXPECT().TakeOverTaskAgentTurn(ctx, int64(101), memParent, memUser, at, 1).Return(true, nil)
	if ok, err := s.TakeOver(ctx, want); err != nil || !ok {
		t.Fatalf("TakeOver = %v, %v", ok, err)
	}
	repo.EXPECT().StartTaskAgentQuestion(ctx, int64(101), memParent, memUser, at).Return(true, nil)
	if ok, err := s.StartQuestion(ctx, 101, at.In(time.FixedZone("west", -8*3600))); err != nil || !ok {
		t.Fatalf("StartQuestion = %v, %v", ok, err)
	}
	if got := MarkedTurn(model.TaskAgentSession{ID: 101, TurnStartedAt: &at, Asked: true}); !got.Asked {
		t.Fatalf("MarkedTurn = %+v, want the question", got)
	}
	repo.EXPECT().EndTaskAgentTurn(ctx, int64(101), memParent, memUser, at, 1).Return(true, nil)
	if ok, err := s.EndTurn(ctx, want); err != nil || !ok {
		t.Fatalf("EndTurn = %v, %v", ok, err)
	}
	repo.EXPECT().ListTurnToolCalls(ctx, int64(101), memParent, at).Return([]model.ToolCall{{ID: 1, CallID: "c", Status: "completed"}, {ID: 2, CallID: "c", Status: "running"}}, nil)
	calls, err := s.TurnCalls(ctx, want)
	if err != nil || !slices.Equal(calls["c"], []agentlink.TakenCall{{Row: 1, Status: "completed"}, {Row: 2, Status: "running"}}) {
		t.Fatalf("TurnCalls = %+v, %v", calls, err)
	}
}

// The next task for an agent is one that names no agent, or names it by any of
// the names it goes by.
func TestNextTaskKeepsToTheCallersAgent(t *testing.T) {
	s, repo, names := newAgentSessionStore(t)
	ctx := context.Background()
	repo.EXPECT().GetNextTask(ctx, memParent, memUser, []int64{0, names.AgentID("claude-acp"), names.AgentID("Claude")}).
		Return(model.Task{ID: 101}, nil)
	if got, err := s.c.NextTask(ctx, []string{"claude-acp", "Claude", "claude-acp", ""}); err != nil || got.ID != 101 {
		t.Errorf("next %+v, %v", got, err)
	}
}
