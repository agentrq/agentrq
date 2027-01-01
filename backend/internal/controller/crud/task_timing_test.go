// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/golang/mock/gomock"
)

// stubAgentNamer answers Names from fixed maps and records the IDs it was
// asked for.
type stubAgentNamer struct {
	agents, models     map[int64]string
	efforts            map[int64]string
	err, effortsErr    error
	agentIDs, modelIDs []int64
}

func (f *stubAgentNamer) AgentID(string) int64 { return 0 }

func (f *stubAgentNamer) Names(_ context.Context, agentIDs, modelIDs []int64) (map[int64]string, map[int64]string, error) {
	f.agentIDs, f.modelIDs = agentIDs, modelIDs
	return f.agents, f.models, f.err
}

func (f *stubAgentNamer) Register(context.Context, entity.TaskAgent) entity.TaskAgent {
	return entity.TaskAgent{}
}
func (f *stubAgentNamer) RegisterEffort(context.Context, string) int64 { return 0 }
func (f *stubAgentNamer) Efforts(context.Context, []int64) (map[int64]string, error) {
	return f.efforts, f.effortsErr
}
func (f *stubAgentNamer) RegisterMode(context.Context, string) int64               { return 0 }
func (f *stubAgentNamer) Modes(context.Context, []int64) (map[int64]string, error) { return nil, nil }

// useAgentNamer rebuilds the test controller so that it names agents through
// namer.
func useAgentNamer(e *testEnv, namer TaskAgentNames) {
	e.controller = New(Params{Repository: e.repo, TaskAgents: namer})
}

func TestGetTask_StateTransitions(t *testing.T) {
	e := newTestController(t)
	namer := &stubAgentNamer{agents: map[int64]string{7: "claude-code"}, models: map[int64]string{9: "Opus"}}
	useAgentNamer(e, namer)

	start := time.Now().Add(-time.Hour)
	e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 1, Status: "completed"}, nil)
	e.repo.EXPECT().ListTaskStateTransitions(gomock.Any(), int64(10)).Return([]model.TaskStateTransition{
		{TaskID: 10, FromState: model.TaskStateNone, ToState: model.TaskStateOngoing, CreatedAt: start},
		{TaskID: 10, FromState: model.TaskStateOngoing, ToState: model.TaskStateCompleted, AgentID: 7, AgentModelID: 9, CreatedAt: start.Add(20 * time.Minute)},
	}, nil)
	e.repo.EXPECT().ListPanoDocsOfTask(gomock.Any(), testUserID, int64(10), gomock.Any()).Return(nil, nil)

	resp, err := e.controller.GetTask(context.Background(), entity.GetTaskRequest{WorkspaceID: 1, TaskID: 10, UserID: testUserIDStr})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resp.StateTransitions) != 2 ||
		resp.StateTransitions[0].FromState != "" || resp.StateTransitions[0].ToState != "ongoing" ||
		resp.StateTransitions[1].FromState != "ongoing" || resp.StateTransitions[1].ToState != "completed" {
		t.Fatalf("transitions = %+v", resp.StateTransitions)
	}
	if resp.StateTransitions[0].Agent != "" || resp.StateTransitions[1].Agent != "claude-code" || resp.StateTransitions[1].AgentModel != "Opus" {
		t.Fatalf("transitions = %+v, want claude-code on Opus named on the change it made and nobody on the first", resp.StateTransitions)
	}
	if len(namer.agentIDs) != 1 || namer.agentIDs[0] != 7 || len(namer.modelIDs) != 1 || namer.modelIDs[0] != 9 {
		t.Fatalf("namer was asked for agents %v and models %v, want agents [7] and models [9]", namer.agentIDs, namer.modelIDs)
	}
	if resp.Timing.WorkedSeconds != 20*60 || resp.Timing.StartToCloseSeconds == nil || *resp.Timing.StartToCloseSeconds != 20*60 {
		t.Fatalf("timing = %+v", resp.Timing)
	}
}

func TestGetTask_StateTransitionsError(t *testing.T) {
	e := newTestController(t)

	e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 1}, nil)
	e.repo.EXPECT().ListTaskStateTransitions(gomock.Any(), int64(10)).Return(nil, errors.New("database unavailable"))

	if _, err := e.controller.GetTask(context.Background(), entity.GetTaskRequest{WorkspaceID: 1, TaskID: 10, UserID: testUserIDStr}); err == nil {
		t.Fatal("expected the history lookup's error")
	}
}

func TestGetTask_AgentNamesError(t *testing.T) {
	e := newTestController(t)
	namer := &stubAgentNamer{err: errors.New("database unavailable")}
	useAgentNamer(e, namer)

	e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 1}, nil)
	e.repo.EXPECT().ListTaskStateTransitions(gomock.Any(), int64(10)).Return([]model.TaskStateTransition{
		{TaskID: 10, ToState: model.TaskStateOngoing, AgentID: 7},
		{TaskID: 10, FromState: model.TaskStateOngoing, ToState: model.TaskStateBlocked, AgentID: 7},
	}, nil)

	if _, err := e.controller.GetTask(context.Background(), entity.GetTaskRequest{WorkspaceID: 1, TaskID: 10, UserID: testUserIDStr}); err == nil {
		t.Fatal("GetTask succeeded, want the namer's error returned")
	}
	if len(namer.agentIDs) != 1 || namer.modelIDs != nil {
		t.Fatalf("namer was asked for agents %v and models %v, want agent 7 once and no models", namer.agentIDs, namer.modelIDs)
	}
}

// Without a namer the history still loads, its agents unnamed.
func TestGetTask_NoTaskAgents(t *testing.T) {
	e := newTestController(t)

	e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 1}, nil)
	e.repo.EXPECT().ListTaskStateTransitions(gomock.Any(), int64(10)).Return([]model.TaskStateTransition{
		{TaskID: 10, ToState: model.TaskStateOngoing, AgentID: 7},
	}, nil)
	e.repo.EXPECT().ListPanoDocsOfTask(gomock.Any(), testUserID, int64(10), gomock.Any()).Return(nil, nil)

	resp, err := e.controller.GetTask(context.Background(), entity.GetTaskRequest{WorkspaceID: 1, TaskID: 10, UserID: testUserIDStr})
	if err != nil || len(resp.StateTransitions) != 1 || resp.StateTransitions[0].Agent != "" {
		t.Fatalf("GetTask = %+v, %v; want the one transition, with no agent name", resp, err)
	}
}

// A listing for cards reads the whole page's history in one query: it names
// each task's latest agent, asking the namer once, and times each task.
func TestListTasks_PreloadAgents(t *testing.T) {
	e := newTestController(t)
	namer := &stubAgentNamer{agents: map[int64]string{7: "claude-code"}, models: map[int64]string{70: "Opus"}, efforts: map[int64]string{700: "High"}}
	useAgentNamer(e, namer)
	t0 := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	at := func(m int) time.Time { return t0.Add(time.Duration(m) * time.Minute) }

	e.repo.EXPECT().ListTasks(gomock.Any(), gomock.Any(), testUserID).Return([]model.Task{
		{ID: 10, Status: "ongoing"}, {ID: 11, Status: "notstarted"}, {ID: 12, Status: "completed"},
	}, nil)
	e.repo.EXPECT().ListTaskHistories(gomock.Any(), []int64{10, 11, 12}).Return(map[int64][]model.TaskStateTransition{
		10: {
			{TaskID: 10, ToState: model.TaskStateOngoing, AgentID: 7, CreatedAt: at(0)},
			{TaskID: 10, FromState: model.TaskStateOngoing, ToState: model.TaskStateBlocked, AgentID: 7, AgentModelID: 70, AgentEffortID: 700, CreatedAt: at(5)},
			{TaskID: 10, FromState: model.TaskStateBlocked, ToState: model.TaskStateOngoing, CreatedAt: at(9)},
		},
		12: {
			{TaskID: 12, ToState: model.TaskStateOngoing, AgentID: 42, CreatedAt: at(0)},
			{TaskID: 12, FromState: model.TaskStateOngoing, ToState: model.TaskStateCompleted, CreatedAt: at(3)},
		},
	}, nil)

	resp, err := e.controller.ListTasks(context.Background(), entity.ListTasksRequest{UserID: testUserIDStr, PreloadAgents: true})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := []string{resp.Tasks[0].Agent, resp.Tasks[1].Agent, resp.Tasks[2].Agent}; got[0] != "claude-code" || got[1] != "" || got[2] != "" {
		t.Fatalf("agents = %q, want claude-code on the first task (the latest change naming one), none on the one no agent changed nor on the one whose agent is unnamed", got)
	}
	if first, last := resp.Tasks[0], resp.Tasks[2]; first.AgentModel != "Opus" || first.AgentEffort != "High" || last.AgentModel != "" || last.AgentEffort != "" {
		t.Fatalf("first = %q at %q, last = %q at %q; want Opus at High, and nothing for an unnamed agent", first.AgentModel, first.AgentEffort, last.AgentModel, last.AgentEffort)
	}
	if len(namer.agentIDs) != 2 {
		t.Fatalf("namer was asked for agents %v, want 7 and 42 in one lookup", namer.agentIDs)
	}
	if tm := resp.Tasks[0].Timing; tm == nil || tm.WorkedSeconds != 300 || tm.WorkingSince == nil || !tm.WorkingSince.Equal(at(9)) || tm.StatusSince == nil || !tm.StatusSince.Equal(at(9)) {
		t.Fatalf("ongoing timing = %+v; want 300s worked, working and ongoing since +9m", tm)
	}
	if resp.Tasks[1].Timing != nil {
		t.Fatalf("no history timing = %+v, want nil", resp.Tasks[1].Timing)
	}
	if tm := resp.Tasks[2].Timing; tm == nil || tm.WorkedSeconds != 180 || tm.WorkingSince != nil || tm.StatusSince == nil || !tm.StatusSince.Equal(at(3)) {
		t.Fatalf("completed timing = %+v; want 180s worked, closed at +3m", tm)
	}
}

// Without the ask, or with no tasks, nothing is looked up.
func TestListTasks_NoAgentLookup(t *testing.T) {
	e := newTestController(t)
	useAgentNamer(e, &stubAgentNamer{})

	e.repo.EXPECT().ListTasks(gomock.Any(), gomock.Any(), testUserID).Return([]model.Task{{ID: 10}}, nil)
	if resp, err := e.controller.ListTasks(context.Background(), entity.ListTasksRequest{UserID: testUserIDStr}); err != nil || resp.Tasks[0].Agent != "" {
		t.Fatalf("ListTasks = %+v, %v; want the task with no agent", resp, err)
	}
	e.repo.EXPECT().ListTasks(gomock.Any(), gomock.Any(), testUserID).Return(nil, nil)
	if resp, err := e.controller.ListTasks(context.Background(), entity.ListTasksRequest{UserID: testUserIDStr, PreloadAgents: true}); err != nil || len(resp.Tasks) != 0 {
		t.Fatalf("ListTasks = %+v, %v; want no tasks", resp, err)
	}
}

func TestListTasks_PreloadAgentsErrors(t *testing.T) {
	t.Run("history", func(t *testing.T) {
		e := newTestController(t)
		useAgentNamer(e, &stubAgentNamer{})
		e.repo.EXPECT().ListTasks(gomock.Any(), gomock.Any(), testUserID).Return([]model.Task{{ID: 10}}, nil)
		e.repo.EXPECT().ListTaskHistories(gomock.Any(), []int64{10}).Return(nil, errors.New("database unavailable"))
		if _, err := e.controller.ListTasks(context.Background(), entity.ListTasksRequest{UserID: testUserIDStr, PreloadAgents: true}); err == nil {
			t.Fatal("ListTasks succeeded, want the history lookup's error")
		}
	})
	t.Run("names", func(t *testing.T) {
		e := newTestController(t)
		useAgentNamer(e, &stubAgentNamer{err: errors.New("database unavailable")})
		e.repo.EXPECT().ListTasks(gomock.Any(), gomock.Any(), testUserID).Return([]model.Task{{ID: 10}}, nil)
		e.repo.EXPECT().ListTaskHistories(gomock.Any(), []int64{10}).Return(map[int64][]model.TaskStateTransition{10: {{TaskID: 10, AgentID: 7}}}, nil)
		if _, err := e.controller.ListTasks(context.Background(), entity.ListTasksRequest{UserID: testUserIDStr, PreloadAgents: true}); err == nil {
			t.Fatal("ListTasks succeeded, want the namer's error")
		}
	})
}

// A live update's agent comes with the model and reasoning level of the same
// change; a failed read of either the changes or the names is an error.
func TestLastTaskAgents(t *testing.T) {
	away := errors.New("database unavailable")
	row := map[int64]model.TaskStateTransition{10: {TaskID: 10, AgentID: 7, AgentModelID: 70, AgentEffortID: 700}}
	for name, tc := range map[string]struct {
		readErr, effortsErr error
		want                entity.TaskAgent
	}{
		"named":           {want: entity.TaskAgent{Name: "claude-code", Model: "Opus", Effort: "High"}},
		"changes failed":  {readErr: away},
		"a level's names": {effortsErr: away},
	} {
		t.Run(name, func(t *testing.T) {
			e := newTestController(t)
			useAgentNamer(e, &stubAgentNamer{agents: map[int64]string{7: "claude-code"}, models: map[int64]string{70: "Opus"}, efforts: map[int64]string{700: "High"}, effortsErr: tc.effortsErr})
			e.repo.EXPECT().ListLastTaskAgents(gomock.Any(), []int64{10}).Return(row, tc.readErr)
			got, err := e.controller.LastTaskAgents(context.Background(), []int64{10})
			if (err != nil) != (tc.want.Name == "") || got[10] != tc.want {
				t.Fatalf("LastTaskAgents = %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}
}

// Without a namer, or with no agent in any history, the names are empty and
// the namer is never asked.
func TestLastTaskAgents_Unnamed(t *testing.T) {
	e := newTestController(t)
	if got, err := e.controller.LastTaskAgents(context.Background(), []int64{10}); err != nil || got != nil {
		t.Fatalf("no namer = %v, %v; want nothing", got, err)
	}

	namer := &stubAgentNamer{}
	useAgentNamer(e, namer)
	e.repo.EXPECT().ListLastTaskAgents(gomock.Any(), []int64{10}).Return(map[int64]model.TaskStateTransition{}, nil)
	if got, err := e.controller.LastTaskAgents(context.Background(), []int64{10}); err != nil || got != nil {
		t.Fatalf("no agents = %v, %v; want nothing", got, err)
	}
	if namer.agentIDs != nil {
		t.Fatalf("namer was asked for %v, want it never asked", namer.agentIDs)
	}
}
