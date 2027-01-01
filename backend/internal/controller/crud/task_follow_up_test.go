// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	modelMapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	mock_repo "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
	"github.com/golang/mock/gomock"
	"gorm.io/datatypes"
)

var errFollowUpDBDown = errors.New("database unavailable")

func followUpRequest() entity.FollowUpTaskRequest {
	return entity.FollowUpTaskRequest{WorkspaceID: 1, TaskID: 10, Text: "Also cover the error path.", UserID: testUserIDStr}
}

// A finished task goes back to notstarted, so the poller hands it over again,
// with the text posted as a follow-up from the human.
func TestFollowUpTask_ReopensAFinishedTask(t *testing.T) {
	for _, status := range []string{"completed", "blocked", "rejected", "notstarted"} {
		t.Run(status, func(t *testing.T) {
			e := newTestController(t)
			task := model.Task{ID: 10, WorkspaceID: 1, UserID: testUserID, Status: status, Assignee: "agent"}
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
			e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)
			e.idgen.EXPECT().NextID().Return(int64(101))
			var posted model.Message
			e.repo.EXPECT().PostMessage(gomock.Any(), gomock.Any(), gomock.Any(), "Status").DoAndReturn(func(_ context.Context, m model.Message, t model.Task, _ ...string) (model.Task, error) {
				posted = m
				return t, nil
			})

			res, err := e.controller.FollowUpTask(context.Background(), followUpRequest())
			if err != nil {
				t.Fatal(err)
			}
			if res.Task.Status != "notstarted" || res.MessageID != 101 {
				t.Errorf("task status %q, message %d; want notstarted and 101", res.Task.Status, res.MessageID)
			}
			if posted.ID != 101 || posted.TaskID != 10 || posted.Sender != "human" || posted.Text != "Also cover the error path." || !IsFollowUp(modelMapper.FromMessageModelToMessageEntity(posted)) || posted.WaitsForAgent {
				t.Errorf("posted %+v, want the human's follow-up, which goes with the task", posted)
			}
		})
	}
}

// An agent still on the task keeps it: only the follow-up is posted.
func TestFollowUpTask_KeepsAnOngoingTaskOngoing(t *testing.T) {
	e := newTestController(t)
	task := model.Task{ID: 10, WorkspaceID: 1, Status: "ongoing", Assignee: "agent"}
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)
	e.idgen.EXPECT().NextID().Return(int64(101))
	e.repo.EXPECT().PostMessage(gomock.Any(), gomock.Any(), gomock.Any(), "Status").DoAndReturn(func(_ context.Context, m model.Message, t model.Task, _ ...string) (model.Task, error) {
		if !m.WaitsForAgent {
			return model.Task{}, errors.New("the follow-up does not wait for the agent on the task")
		}
		return t, nil
	})

	res, err := e.controller.FollowUpTask(context.Background(), followUpRequest())
	if err != nil || res.Task.Status != "ongoing" {
		t.Fatalf("FollowUpTask = %+v, %v; want the task still ongoing", res, err)
	}
}

type denyMessages struct{ *stubLimiter }

func (denyMessages) AllowMessage(int64) bool { return false }

func TestFollowUpTask_Refuses(t *testing.T) {
	for name, tc := range map[string]struct {
		text   string
		expect func(e *testEnv)
		want   error
	}{
		"blank text": {text: " \n", want: errFollowUpText},
		"no workspace": {expect: func(e *testEnv) {
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(model.Workspace{}, errFollowUpDBDown)
		}, want: errFollowUpDBDown},
		"no task": {expect: func(e *testEnv) {
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
			e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{}, errFollowUpDBDown)
		}, want: errFollowUpDBDown},
		"the human's task": {expect: func(e *testEnv) {
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
			e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, Status: "completed", Assignee: "human"}, nil)
		}, want: errFollowUpAssignee},
		"a schedule": {expect: func(e *testEnv) {
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
			e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, Status: "cron", Assignee: "agent"}, nil)
		}, want: errFollowUpCron},
		"not saved": {expect: func(e *testEnv) {
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
			e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, Status: "completed", Assignee: "agent"}, nil)
			e.idgen.EXPECT().NextID().Return(int64(101))
			e.repo.EXPECT().PostMessage(gomock.Any(), gomock.Any(), gomock.Any(), "Status").Return(model.Task{}, errFollowUpDBDown)
		}, want: errFollowUpDBDown},
	} {
		t.Run(name, func(t *testing.T) {
			e := newTestController(t)
			if tc.expect != nil {
				tc.expect(e)
			}
			req := followUpRequest()
			if tc.text != "" {
				req.Text = tc.text
			}
			if _, err := e.controller.FollowUpTask(context.Background(), req); !errors.Is(err, tc.want) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

// A flood of follow-ups is held to the message limit, before any read.
func TestFollowUpTask_RateLimited(t *testing.T) {
	c := &controller{repository: mock_repo.NewMockRepository(gomock.NewController(t)), limiter: denyMessages{&stubLimiter{}}}
	if _, err := c.FollowUpTask(context.Background(), followUpRequest()); !errors.Is(err, errRateLimited) {
		t.Errorf("err = %v, want the rate limit", err)
	}
}

func TestIsFollowUp(t *testing.T) {
	for meta, want := range map[string]bool{
		`{"followUp":true}`:             true,
		`{"followUp":false}`:            false,
		`{"type":"permission_request"}`: false,
		`not json`:                      false,
		``:                              false,
	} {
		if got := IsFollowUp(modelMapper.FromMessageModelToMessageEntity(model.Message{Metadata: datatypes.JSON(meta)})); got != want {
			t.Errorf("IsFollowUp(%q) = %v, want %v", meta, got, want)
		}
	}
}

// A follow-up posted as the agent takes the task up waits for that agent, and
// one refused by what the task has become is not kept.
func TestFollowUpTask_DecidedByTheTaskItIsWrittenOn(t *testing.T) {
	read := model.Task{ID: 10, WorkspaceID: 1, UserID: testUserID, Status: "notstarted", Assignee: "agent"}
	for name, now := range map[string]model.Task{
		"taken up":            {Status: "ongoing", Assignee: "agent"},
		"given to the person": {Status: "blocked", Assignee: "human"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newTestController(t)
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
			e.idgen.EXPECT().NextID().Return(int64(101))
			gomock.InOrder(
				e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(read, nil),
				e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(now, nil),
			)
			var waits []bool
			e.repo.EXPECT().PostMessage(gomock.Any(), gomock.Any(), gomock.Any(), "Status").DoAndReturn(func(_ context.Context, m model.Message, task model.Task, _ ...string) (model.Task, error) {
				waits = append(waits, m.WaitsForAgent)
				if len(waits) == 1 {
					return model.Task{}, base.ErrVersionConflict
				}
				return task, nil
			}).MinTimes(1)

			_, err := e.controller.FollowUpTask(context.Background(), followUpRequest())
			if now.Assignee == "human" {
				if !errors.Is(err, errFollowUpAssignee) || len(waits) != 1 {
					t.Errorf("err %v after %d writes, want it refused and not written again", err, len(waits))
				}
				return
			}
			if err != nil || len(waits) != 2 || waits[0] || !waits[1] {
				t.Errorf("err %v, waiting %v; want the second write to wait for the agent", err, waits)
			}
		})
	}
}

// A write refused because another task is ongoing counts the others, though
// decide had already set this one to ongoing.
func TestAsItStands_NamesTheOtherOngoingTasks(t *testing.T) {
	repo := mock_repo.NewMockRepository(gomock.NewController(t))
	c := &controller{repository: repo}
	repo.EXPECT().ListTasks(gomock.Any(), gomock.Any(), testUserID).Return([]model.Task{{ID: 11, Title: "other"}, {ID: 12}}, nil)
	repo.EXPECT().CountTasks(gomock.Any(), gomock.Any(), testUserID).Return(int64(2), nil)
	_, err := c.asItStands(context.Background(), model.Task{ID: 10, WorkspaceID: 1, UserID: testUserID, Status: "notstarted"},
		func(next *model.Task) ([]string, error) {
			next.Status = "ongoing"
			return []string{"Status"}, nil
		},
		func(model.Task, []string) (model.Task, error) { return model.Task{}, base.ErrOtherOngoing })
	var other *entity.OngoingTaskError
	if !errors.As(err, &other) || other.TaskID != 11 || other.More != 1 {
		t.Fatalf("got %v, want task 11 named and 1 more", err)
	}
}

// The other one may have moved on before it could be named.
func TestAsItStands_RefusesThoughTheOtherMovedOn(t *testing.T) {
	repo := mock_repo.NewMockRepository(gomock.NewController(t))
	c := &controller{repository: repo}
	repo.EXPECT().ListTasks(gomock.Any(), gomock.Any(), testUserID).Return(nil, nil)
	_, err := c.asItStands(context.Background(), model.Task{ID: 10, WorkspaceID: 1, UserID: testUserID, Status: "notstarted"},
		func(*model.Task) ([]string, error) { return []string{"Status"}, nil },
		func(model.Task, []string) (model.Task, error) { return model.Task{}, base.ErrOtherOngoing })
	if !errors.Is(err, entity.ErrAnotherTaskOngoing) {
		t.Fatalf("got %v", err)
	}
}
