// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"testing"

	"github.com/golang/mock/gomock"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// A task read on its own names the agent, model and reasoning level behind
// each reply, and nothing on a person's message.
func TestGetTask_NamesEachReply(t *testing.T) {
	e := newTestController(t)
	names := withTaskAgents(e)
	codex := names.Register(context.Background(), entity.TaskAgent{Name: "codex-acp", Model: "GPT-5", Effort: "High"})

	e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 1, Messages: []model.Message{
		{ID: 1, TaskID: 10, Sender: "human", Text: "go"},
		{ID: 2, TaskID: 10, Sender: "agent", Text: "done", AgentID: codex.ID, AgentModelID: codex.ModelID, AgentEffortID: codex.EffortID},
	}}, nil)
	e.repo.EXPECT().ListTaskStateTransitions(gomock.Any(), int64(10)).Return(nil, nil)
	e.repo.EXPECT().ListPanoDocsOfTask(gomock.Any(), testUserID, int64(10), gomock.Any()).Return(nil, nil)

	resp, err := e.controller.GetTask(context.Background(), entity.GetTaskRequest{WorkspaceID: 1, TaskID: 10, UserID: testUserIDStr})
	if err != nil {
		t.Fatal(err)
	}
	if m := resp.Task.Messages[0]; m.Agent != "" || m.AgentModel != "" || m.AgentEffort != "" {
		t.Errorf("the person's message is named %q/%q/%q, want nothing", m.Agent, m.AgentModel, m.AgentEffort)
	}
	if m := resp.Task.Messages[1]; m.Agent != "codex-acp" || m.AgentModel != "GPT-5" || m.AgentEffort != "High" {
		t.Errorf("the reply is named %q/%q/%q, want codex-acp/GPT-5/High", m.Agent, m.AgentModel, m.AgentEffort)
	}
}

// A task whose replies cannot be named is not read.
func TestGetTask_ReplyNamesError(t *testing.T) {
	e := newTestController(t)
	withTaskAgents(e)
	e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 1, Messages: []model.Message{
		{ID: 2, TaskID: 10, Sender: "agent", AgentID: 70},
	}}, nil)
	e.repo.EXPECT().ListTaskStateTransitions(gomock.Any(), int64(10)).Return(nil, nil)
	e.repo.EXPECT().ListPanoDocsOfTask(gomock.Any(), testUserID, int64(10), gomock.Any()).Return(nil, nil)
	e.repo.EXPECT().ListAgents(gomock.Any(), []int64{70}).Return(nil, errors.New("database unavailable"))

	if _, err := e.controller.GetTask(context.Background(), entity.GetTaskRequest{WorkspaceID: 1, TaskID: 10, UserID: testUserIDStr}); err == nil {
		t.Fatal("read a task whose replies could not be named, want the error")
	}
}

func TestMessageWriters(t *testing.T) {
	ctx := context.Background()

	t.Run("no namer names nobody", func(t *testing.T) {
		e := newTestController(t)
		got, err := e.controller.MessageWriters(ctx, []model.Message{{ID: 1, AgentID: 7}})
		if err != nil || got != nil {
			t.Fatalf("= %v, %v, want nothing", got, err)
		}
	})

	t.Run("no reply names an agent: nothing is looked up", func(t *testing.T) {
		e := newTestController(t)
		withTaskAgents(e)
		got, err := e.controller.MessageWriters(ctx, []model.Message{{ID: 1, Sender: "human"}})
		if err != nil || got != nil {
			t.Fatalf("= %v, %v, want nothing", got, err)
		}
	})

	t.Run("a name no table holds is left out", func(t *testing.T) {
		e := newTestController(t)
		withTaskAgents(e)
		e.repo.EXPECT().ListAgents(gomock.Any(), []int64{70}).Return(nil, nil)
		got, err := e.controller.MessageWriters(ctx, []model.Message{{ID: 1, AgentID: 70}})
		if err != nil || len(got) != 0 {
			t.Fatalf("= %v, %v, want nobody named", got, err)
		}
	})

	t.Run("a reasoning level that cannot be read fails", func(t *testing.T) {
		e := newTestController(t)
		names := withTaskAgents(e)
		codex := names.Register(ctx, entity.TaskAgent{Name: "codex-acp"})
		e.repo.EXPECT().ListAgentEfforts(gomock.Any(), []int64{80}).Return(nil, errors.New("database unavailable"))
		if _, err := e.controller.MessageWriters(ctx, []model.Message{{ID: 1, AgentID: codex.ID, AgentEffortID: 80}}); err == nil {
			t.Fatal("named the replies without their reasoning level, want the error")
		}
	})
}
