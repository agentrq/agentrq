// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/golang/mock/gomock"

	"github.com/agentrq/agentrq/backend/internal/controller/taskagent"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/kv"
)

// withTaskAgents rebuilds the test controller so that it files and names a
// task's choice through a real taskagent controller over the same mock
// repository, and returns that controller.
func withTaskAgents(e *testEnv) taskagent.Controller {
	names := taskagent.New(taskagent.Params{Repository: e.repo, KV: kv.New(), Interval: time.Hour})
	e.controller = New(Params{IDGen: e.idgen, Repository: e.repo, Storage: e.storage, Image: e.image, PubSub: e.pubsub, TaskAgents: names})
	return names
}

// choiceOf is the IDs and names taskagent files a choice under.
func choiceOf(names taskagent.Controller, agent, model, effort string) entity.Task {
	ctx := context.Background()
	named := names.Register(ctx, entity.TaskAgent{Name: agent, Model: model})
	return entity.Task{ChosenAgent: agent, ChosenModel: model, ChosenEffort: effort,
		ChosenAgentID: named.ID, ChosenModelID: named.ModelID, ChosenEffortID: names.RegisterEffort(ctx, effort)}
}

// A new task keeps only the IDs of its choice, and is answered with the
// names as they were filed.
func TestCreateTask_KeepsTheChoiceAsIDs(t *testing.T) {
	e := newTestController(t)
	names := withTaskAgents(e)
	want := choiceOf(names, "claude-acp", "opus", "high")

	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.idgen.EXPECT().NextID().Return(int64(42))
	e.repo.EXPECT().CreateTask(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, m model.Task) (model.Task, error) {
		if m.AgentID != want.ChosenAgentID || m.AgentModelID != want.ChosenModelID || m.AgentEffortID != want.ChosenEffortID {
			t.Errorf("stored %d/%d/%d, want the IDs of claude-acp, opus and high", m.AgentID, m.AgentModelID, m.AgentEffortID)
		}
		if m.AgentModeID != names.RegisterMode(context.Background(), "plan") {
			t.Errorf("stored mode %d, want the ID of plan", m.AgentModeID)
		}
		return m, nil
	})
	resp, err := e.controller.CreateTask(context.Background(), entity.CreateTaskRequest{UserID: testUserIDStr,
		Task: entity.Task{Assignee: "agent", WorkspaceID: 1, Title: "t", ChosenAgent: " claude-acp ", ChosenModel: "opus", ChosenEffort: "high", ChosenMode: " plan "}})
	if err != nil {
		t.Fatal(err)
	}
	if got := resp.Task; got.ChosenAgent != "claude-acp" || got.ChosenModel != "opus" || got.ChosenEffort != "high" || got.ChosenMode != "plan" {
		t.Fatalf("answered %q/%q/%q/%q, want claude-acp/opus/high/plan", got.ChosenAgent, got.ChosenModel, got.ChosenEffort, got.ChosenMode)
	}
}

// A model or level with no agent is no choice, and a task with none, or a
// server with nothing to file names with, keeps none.
func TestCreateTask_NoAgentIsNoChoice(t *testing.T) {
	for _, filed := range []bool{true, false} {
		e := newTestController(t)
		if filed {
			withTaskAgents(e)
		}
		e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
		e.idgen.EXPECT().NextID().Return(int64(42))
		e.repo.EXPECT().CreateTask(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, m model.Task) (model.Task, error) {
			if m.AgentID != 0 || m.AgentModelID != 0 || m.AgentEffortID != 0 || m.AgentModeID != 0 {
				t.Errorf("stored %d/%d/%d/%d, want no choice", m.AgentID, m.AgentModelID, m.AgentEffortID, m.AgentModeID)
			}
			return m, nil
		})
		agent := ""
		if !filed {
			agent = "claude-acp"
		}
		resp, err := e.controller.CreateTask(context.Background(), entity.CreateTaskRequest{UserID: testUserIDStr,
			Task: entity.Task{Assignee: "agent", WorkspaceID: 1, Title: "t", ChosenAgent: agent, ChosenModel: "opus", ChosenEffort: "high", ChosenMode: "plan"}})
		if err != nil {
			t.Fatal(err)
		}
		if got := resp.Task; got.ChosenAgent != "" || got.ChosenModel != "" || got.ChosenEffort != "" || got.ChosenMode != "" {
			t.Fatalf("filed %v: answered %q/%q/%q, want no choice", filed, got.ChosenAgent, got.ChosenModel, got.ChosenEffort)
		}
	}
}

// An agent chosen with no level keeps none.
func TestCreateTask_AgentWithoutALevel(t *testing.T) {
	e := newTestController(t)
	names := withTaskAgents(e)
	want := choiceOf(names, "claude-acp", "opus", "")
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.idgen.EXPECT().NextID().Return(int64(42))
	e.repo.EXPECT().CreateTask(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, m model.Task) (model.Task, error) {
		if m.AgentID != want.ChosenAgentID || m.AgentModelID != want.ChosenModelID || m.AgentEffortID != 0 || m.AgentModeID != 0 {
			t.Errorf("stored %d/%d/%d, want claude-acp on opus at no level", m.AgentID, m.AgentModelID, m.AgentEffortID)
		}
		return m, nil
	})
	resp, err := e.controller.CreateTask(context.Background(), entity.CreateTaskRequest{UserID: testUserIDStr,
		Task: entity.Task{Assignee: "agent", WorkspaceID: 1, Title: "t", ChosenAgent: "claude-acp", ChosenModel: "opus", ChosenEffort: "  ", ChosenMode: " "}})
	if err != nil {
		t.Fatal(err)
	}
	if got := resp.Task; got.ChosenAgent != "claude-acp" || got.ChosenModel != "opus" || got.ChosenEffort != "" || got.ChosenMode != "" {
		t.Fatalf("answered %q/%q/%q, want claude-acp/opus and no level", got.ChosenAgent, got.ChosenModel, got.ChosenEffort)
	}
}

// A scheduled task's edit replaces its choice, which its runs copy.
func TestUpdateScheduledTask_ReplacesTheChoice(t *testing.T) {
	e := newTestController(t)
	names := withTaskAgents(e)
	want := choiceOf(names, "gemini", "pro", "low")
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 1, Status: "cron", AgentID: 1, AgentModelID: 2, AgentEffortID: 3}, nil)
	e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), "Status", "CronSchedule", "CronDueAt", "Title", "Body", "Assignee", "AllowAllCommands", "ClearContext", "AgentID", "AgentModelID", "AgentEffortID", "AgentModeID").
		DoAndReturn(func(_ context.Context, m model.Task, _ ...string) (model.Task, error) {
			if m.AgentID != want.ChosenAgentID || m.AgentModelID != want.ChosenModelID || m.AgentEffortID != want.ChosenEffortID || m.AgentModeID != names.RegisterMode(context.Background(), "ask") {
				t.Errorf("stored %d/%d/%d, want the IDs of gemini, pro and low", m.AgentID, m.AgentModelID, m.AgentEffortID)
			}
			return m, nil
		})
	resp, err := e.controller.UpdateScheduledTask(context.Background(), entity.UpdateScheduledTaskRequest{
		WorkspaceID: 1, TaskID: 10, Title: "t", CronSchedule: "0 9 * * 1", UserID: testUserIDStr,
		ChosenAgent: "gemini", ChosenModel: "pro", ChosenEffort: "low", ChosenMode: "ask",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := resp.Task; got.ChosenAgent != "gemini" || got.ChosenModel != "pro" || got.ChosenEffort != "low" || got.ChosenMode != "ask" {
		t.Fatalf("answered %q/%q/%q, want gemini/pro/low", got.ChosenAgent, got.ChosenModel, got.ChosenEffort)
	}
}

// A page of tasks is named from kv, and the tables are read once each for
// the names it has never seen.
func TestListTasks_NamesEachChoice(t *testing.T) {
	e := newTestController(t)
	names := withTaskAgents(e)
	known := choiceOf(names, "claude-acp", "opus", "high")
	rows := []model.Task{
		{ID: 1, AgentID: known.ChosenAgentID, AgentModelID: known.ChosenModelID, AgentEffortID: known.ChosenEffortID},
		{ID: 2, AgentID: known.ChosenAgentID, AgentModelID: 70, AgentEffortID: 80, AgentModeID: 90},
		{ID: 3, AgentID: known.ChosenAgentID, AgentModelID: 70, AgentEffortID: 80},
		{ID: 4},
	}
	e.repo.EXPECT().ListTasks(gomock.Any(), gomock.Any(), testUserID).Return(rows, nil)
	e.repo.EXPECT().ListAgentModels(gomock.Any(), []int64{70}).Return([]model.AgentModel{{ID: 70, Name: "sonnet"}}, nil)
	e.repo.EXPECT().ListAgentEfforts(gomock.Any(), []int64{80}).Return([]model.AgentEffort{{ID: 80, Name: "low"}}, nil)
	e.repo.EXPECT().ListAgentModes(gomock.Any(), []int64{90}).Return([]model.AgentMode{{ID: 90, Name: "plan"}}, nil)
	resp, err := e.controller.ListTasks(context.Background(), entity.ListTasksRequest{UserID: testUserIDStr})
	if err != nil {
		t.Fatal(err)
	}
	want := [][3]string{{"claude-acp", "opus", "high"}, {"claude-acp", "sonnet", "low"}, {"claude-acp", "sonnet", "low"}, {}}
	for i, task := range resp.Tasks {
		if got := [3]string{task.ChosenAgent, task.ChosenModel, task.ChosenEffort}; got != want[i] {
			t.Errorf("task %d named %q, want %q", task.ID, got, want[i])
		}
	}
	if resp.Tasks[1].ChosenMode != "plan" || resp.Tasks[0].ChosenMode != "" {
		t.Errorf("modes = %q, %q; want none, then plan", resp.Tasks[0].ChosenMode, resp.Tasks[1].ChosenMode)
	}
}

// A page whose choices cannot be named fails, as one whose agents cannot.
func TestListTasks_ChoicesThatCannotBeNamed(t *testing.T) {
	for _, failing := range []string{"models", "efforts", "modes"} {
		e := newTestController(t)
		withTaskAgents(e)
		e.repo.EXPECT().ListTasks(gomock.Any(), gomock.Any(), testUserID).Return([]model.Task{{ID: 1, AgentID: 5, AgentModelID: 7, AgentEffortID: 8, AgentModeID: 9}}, nil)
		e.repo.EXPECT().ListAgents(gomock.Any(), []int64{5}).Return(nil, nil)
		switch failing {
		case "models":
			e.repo.EXPECT().ListAgentModels(gomock.Any(), []int64{7}).Return(nil, errors.New("database unavailable"))
		case "efforts":
			e.repo.EXPECT().ListAgentModels(gomock.Any(), []int64{7}).Return(nil, nil)
			e.repo.EXPECT().ListAgentEfforts(gomock.Any(), []int64{8}).Return(nil, errors.New("database unavailable"))
		default:
			e.repo.EXPECT().ListAgentModels(gomock.Any(), []int64{7}).Return(nil, nil)
			e.repo.EXPECT().ListAgentEfforts(gomock.Any(), []int64{8}).Return(nil, nil)
			e.repo.EXPECT().ListAgentModes(gomock.Any(), []int64{9}).Return(nil, errors.New("database unavailable"))
		}
		if _, err := e.controller.ListTasks(context.Background(), entity.ListTasksRequest{UserID: testUserIDStr}); err == nil {
			t.Errorf("%s failing: listed, want the error", failing)
		}
	}
}

// A task read on its own is named with its choice; one that cannot be named
// is not read.
func TestGetTask_NamesTheChoice(t *testing.T) {
	for _, fail := range []bool{false, true} {
		e := newTestController(t)
		names := withTaskAgents(e)
		known := choiceOf(names, "claude-acp", "opus", "high")
		effortID := known.ChosenEffortID
		if fail {
			effortID = 80
		}
		e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 1,
			AgentID: known.ChosenAgentID, AgentModelID: known.ChosenModelID, AgentEffortID: effortID}, nil)
		e.repo.EXPECT().ListTaskStateTransitions(gomock.Any(), int64(10)).Return(nil, nil)
		e.repo.EXPECT().ListPanoDocsOfTask(gomock.Any(), testUserID, int64(10), gomock.Any()).Return(nil, nil)
		if fail {
			e.repo.EXPECT().ListAgentEfforts(gomock.Any(), []int64{80}).Return(nil, errors.New("database unavailable"))
		}
		resp, err := e.controller.GetTask(context.Background(), entity.GetTaskRequest{WorkspaceID: 1, TaskID: 10, UserID: testUserIDStr})
		if fail {
			if err == nil {
				t.Error("read a task whose choice could not be named, want the error")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if got := resp.Task; got.ChosenAgent != "claude-acp" || got.ChosenModel != "opus" || got.ChosenEffort != "high" {
			t.Fatalf("named %q/%q/%q, want claude-acp/opus/high", got.ChosenAgent, got.ChosenModel, got.ChosenEffort)
		}
	}
}
