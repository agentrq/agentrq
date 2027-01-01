// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/golang/mock/gomock"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	modelMapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	mock_repo "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
)

func handOffRequest() entity.HandOffTaskRequest {
	return entity.HandOffTaskRequest{WorkspaceID: 1, TaskID: 10, UserID: testUserIDStr, Agent: "codex-acp", Model: "gpt-5", Effort: "high", Text: " Pick it up from the fork path "}
}

// A handoff names the new agent, model and level on the task, posts the
// divider and the text as a follow-up, forgets the old session and puts the
// task back to notstarted, so the new agent is handed it afresh.
func TestHandOffTask_GivesTheTaskToTheNewAgent(t *testing.T) {
	e := newTestController(t)
	names := withTaskAgents(e)
	claude := names.Register(context.Background(), entity.TaskAgent{Name: "claude-code"})
	codex := choiceOf(names, "codex-acp", "gpt-5", "high")

	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 1, UserID: testUserID,
		Status: "ongoing", Assignee: "agent", AgentID: claude.ID}, nil)
	e.idgen.EXPECT().NextID().Return(int64(101))
	e.idgen.EXPECT().NextID().Return(int64(102))
	var posted []model.Message
	e.repo.EXPECT().CreateMessage(gomock.Any(), gomock.Any()).Times(2).DoAndReturn(func(_ context.Context, m model.Message) error {
		posted = append(posted, m)
		return nil
	})
	var saved model.Task
	e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), "AgentID", "AgentModelID", "AgentEffortID", "AgentModeID", "Status").DoAndReturn(func(_ context.Context, m model.Task, _ ...string) (model.Task, error) {
		saved = m
		return m, nil
	})
	at := time.Now().UTC()
	e.repo.EXPECT().GetTaskAgentSession(gomock.Any(), int64(10), int64(1), testUserID).Return(model.TaskAgentSession{ID: 10, TurnStartedAt: &at}, nil)
	// One read again as the task is the new agent's, and not to be read then.
	e.repo.EXPECT().GetTaskAgentSession(gomock.Any(), int64(10), int64(1), testUserID).Return(model.TaskAgentSession{}, errFollowUpDBDown)
	e.repo.EXPECT().DeleteTaskAgentSession(gomock.Any(), int64(10)).Return(nil)

	res, err := e.controller.HandOffTask(context.Background(), handOffRequest())
	if err != nil {
		t.Fatal(err)
	}
	if saved.Status != "notstarted" || saved.AgentID != codex.ChosenAgentID || saved.AgentModelID != codex.ChosenModelID || saved.AgentEffortID != codex.ChosenEffortID {
		t.Errorf("saved %+v, want notstarted for codex-acp on gpt-5 at high", saved)
	}
	if res.LeftTurn == nil || res.LeftTurn.TaskID != 10 || !res.LeftTurn.StartedAt.Equal(at) {
		t.Errorf("left %+v, want the turn that was running", res.LeftTurn)
	}
	if got := res.Task; got.Status != "notstarted" || got.ChosenAgent != "codex-acp" || got.ChosenModel != "gpt-5" || got.ChosenEffort != "high" {
		t.Errorf("answered %+v, want the task for codex-acp on gpt-5 at high", got)
	}
	if len(posted) != 2 {
		t.Fatalf("posted %d messages, want the divider and the follow-up", len(posted))
	}
	divider := posted[0]
	var meta map[string]string
	_ = json.Unmarshal(divider.Metadata, &meta)
	if want := map[string]string{"type": MessageTypeAgentHandoff, "from": "claude-code", "to": "codex-acp", "model": "gpt-5", "effort": "high"}; divider.ID != 101 || divider.Sender != "human" || !equalMaps(meta, want) {
		t.Errorf("divider %d from %s with %v, want 101 from the human with %v", divider.ID, divider.Sender, meta, want)
	}
	if divider.Text != "Handed off · claude-code → codex-acp · gpt-5 · high" {
		t.Errorf("divider text = %q", divider.Text)
	}
	if f := posted[1]; f.ID != 102 || f.Sender != "human" || f.Text != "Pick it up from the fork path" || !IsFollowUp(modelMapper.FromMessageModelToMessageEntity(f)) {
		t.Errorf("follow-up %+v, want the human's text as a follow-up", f)
	}
}

// A task no agent was named on, handed off without text, gets the divider
// alone, naming only where it goes.
func TestHandOffTask_FromNobodyWithoutText(t *testing.T) {
	e := newTestController(t)
	withTaskAgents(e)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 1, Status: "completed", Assignee: "agent"}, nil)
	e.idgen.EXPECT().NextID().Return(int64(101))
	var posted model.Message
	e.repo.EXPECT().CreateMessage(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, m model.Message) error {
		posted = m
		return nil
	})
	e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, m model.Task, _ ...string) (model.Task, error) {
		return m, nil
	})
	e.repo.EXPECT().GetTaskAgentSession(gomock.Any(), int64(10), int64(1), testUserID).Return(model.TaskAgentSession{}, base.ErrNotFound).Times(2)
	e.repo.EXPECT().DeleteTaskAgentSession(gomock.Any(), int64(10)).Return(nil)

	req := handOffRequest()
	req.Model, req.Effort, req.Text = "", "", " "
	if _, err := e.controller.HandOffTask(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if posted.Text != "Handed off · to codex-acp" || string(posted.Metadata) != `{"type":"agent_handoff","to":"codex-acp"}` {
		t.Errorf("divider %q with %s, want it to name only codex-acp", posted.Text, posted.Metadata)
	}
}

func TestHandOffTask_Refuses(t *testing.T) {
	agentTask := func(e *testEnv, task model.Task) {
		e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
		e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)
	}
	handedOver := func(e *testEnv) {
		agentTask(e, model.Task{ID: 10, Status: "ongoing", Assignee: "agent"})
		e.repo.EXPECT().GetTaskAgentSession(gomock.Any(), int64(10), int64(1), testUserID).Return(model.TaskAgentSession{}, base.ErrNotFound)
		e.idgen.EXPECT().NextID().Return(int64(101)).AnyTimes()
		e.repo.EXPECT().CreateMessage(gomock.Any(), gomock.Any()).Return(nil).Times(2)
	}
	for name, tc := range map[string]struct {
		agent  string
		expect func(e *testEnv)
		want   error
	}{
		"no workspace": {expect: func(e *testEnv) {
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(model.Workspace{}, errFollowUpDBDown)
		}, want: errFollowUpDBDown},
		"no task": {expect: func(e *testEnv) {
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
			e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{}, errFollowUpDBDown)
		}, want: errFollowUpDBDown},
		"the human's task": {expect: func(e *testEnv) { agentTask(e, model.Task{ID: 10, Assignee: "human"}) }, want: errHandOffAssignee},
		"a schedule":       {expect: func(e *testEnv) { agentTask(e, model.Task{ID: 10, Status: "cron", Assignee: "agent"}) }, want: errHandOffCron},
		"no agent named":   {agent: " ", expect: func(e *testEnv) { agentTask(e, model.Task{ID: 10, Status: "ongoing", Assignee: "agent"}) }, want: errHandOffAgent},
		"the old agent unnamed": {expect: func(e *testEnv) {
			agentTask(e, model.Task{ID: 10, Status: "ongoing", Assignee: "agent", AgentID: 70})
			e.repo.EXPECT().ListAgents(gomock.Any(), []int64{70}).Return(nil, errFollowUpDBDown)
		}, want: errFollowUpDBDown},
		"divider not saved": {expect: func(e *testEnv) {
			agentTask(e, model.Task{ID: 10, Status: "ongoing", Assignee: "agent"})
			e.repo.EXPECT().GetTaskAgentSession(gomock.Any(), int64(10), int64(1), testUserID).Return(model.TaskAgentSession{}, base.ErrNotFound)
			e.idgen.EXPECT().NextID().Return(int64(101)).Times(2)
			e.repo.EXPECT().CreateMessage(gomock.Any(), gomock.Any()).Return(errFollowUpDBDown)
		}, want: errFollowUpDBDown},
		"task not saved": {expect: func(e *testEnv) {
			handedOver(e)
			e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(model.Task{}, errFollowUpDBDown)
		}, want: errFollowUpDBDown},
		"turn not read, before anything is written": {expect: func(e *testEnv) {
			agentTask(e, model.Task{ID: 10, Status: "ongoing", Assignee: "agent"})
			e.repo.EXPECT().GetTaskAgentSession(gomock.Any(), int64(10), int64(1), testUserID).Return(model.TaskAgentSession{}, errFollowUpDBDown)
		}, want: errFollowUpDBDown},
		"session not forgotten": {expect: func(e *testEnv) {
			handedOver(e)
			e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(model.Task{ID: 10}, nil)
			e.repo.EXPECT().GetTaskAgentSession(gomock.Any(), int64(10), int64(1), testUserID).Return(model.TaskAgentSession{}, base.ErrNotFound)
			e.repo.EXPECT().DeleteTaskAgentSession(gomock.Any(), int64(10)).Return(errFollowUpDBDown)
		}, want: errFollowUpDBDown},
	} {
		t.Run(name, func(t *testing.T) {
			e := newTestController(t)
			withTaskAgents(e)
			if tc.expect != nil {
				tc.expect(e)
			}
			req := handOffRequest()
			if tc.agent != "" {
				req.Agent = tc.agent
			}
			if _, err := e.controller.HandOffTask(context.Background(), req); !errors.Is(err, tc.want) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

// A task its agent already has is no handoff: a conflict, saying whose it is.
func TestHandOffTask_SameAgent(t *testing.T) {
	e := newTestController(t)
	names := withTaskAgents(e)
	codex := names.Register(context.Background(), entity.TaskAgent{Name: "codex-acp"})
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, Status: "ongoing", Assignee: "agent", AgentID: codex.ID}, nil)

	_, err := e.controller.HandOffTask(context.Background(), handOffRequest())
	var refused *entity.HandOffError
	if !errors.As(err, &refused) || !refused.Conflict || refused.Message != "the task is already codex-acp's" {
		t.Errorf("err = %v, want a conflict saying the task is already codex-acp's", err)
	}
}

// A flood of handoffs is held to the message limit, before any read.
func TestHandOffTask_RateLimited(t *testing.T) {
	c := &controller{repository: mock_repo.NewMockRepository(gomock.NewController(t)), limiter: denyMessages{&stubLimiter{}}}
	if _, err := c.HandOffTask(context.Background(), handOffRequest()); !errors.Is(err, errRateLimited) {
		t.Errorf("err = %v, want the rate limit", err)
	}
}

func equalMaps(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// The task changed as it was being handed off is read again: one scheduled
// since is refused, and one that cannot be read is not written.
func TestHandOffTask_Overtaken(t *testing.T) {
	down := errors.New("database unavailable")
	for name, tc := range map[string]struct {
		again model.Task
		err   error
		want  error
	}{
		"scheduled since": {again: model.Task{ID: 10, Status: "cron"}, want: errHandOffCron},
		"not to be read":  {err: down, want: down},
	} {
		t.Run(name, func(t *testing.T) {
			e := newTestController(t)
			withTaskAgents(e)
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
			e.repo.EXPECT().GetTaskAgentSession(gomock.Any(), int64(10), int64(1), testUserID).Return(model.TaskAgentSession{}, base.ErrNotFound)
			read := e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 1, UserID: testUserID, Status: "ongoing", Assignee: "agent"}, nil)
			e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(tc.again, tc.err).After(read)
			e.idgen.EXPECT().NextID().Return(int64(101)).AnyTimes()
			e.repo.EXPECT().CreateMessage(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
			e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(model.Task{}, base.ErrVersionConflict)

			if _, err := e.controller.HandOffTask(context.Background(), handOffRequest()); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}
