// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	mock_pubsub "github.com/agentrq/agentrq/backend/internal/service/mocks/pubsub"
	mock_repo "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
)

// A moved task joins the end of its new queue, by the rule a new task does,
// and its move is announced as one, naming both workspaces.
func TestMoveTask_JoinsTheEndOfTheNewQueueAndAnnouncesTheMove(t *testing.T) {
	ctrl := gomock.NewController(t)
	repo := mock_repo.NewMockRepository(ctrl)
	psSvc := mock_pubsub.NewMockService(ctrl)
	var events []entity.CRUDEvent
	psSvc.EXPECT().Publish(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, req pubsub.PublishRequest) (*pubsub.PublishResponse, error) {
		events = append(events, req.Event.(entity.CRUDEvent))
		return &pubsub.PublishResponse{}, nil
	}).AnyTimes()
	c := New(Params{Repository: repo, PubSub: psSvc})

	before := float64(time.Now().UnixMilli()) / 1000.0
	repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	repo.EXPECT().GetWorkspace(gomock.Any(), int64(2), testUserID).Return(model.Workspace{ID: 2, UserID: testUserID}, nil)
	repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 1, UserID: testUserID, Status: "notstarted", SortOrder: 3}, nil)
	var written model.Task
	repo.EXPECT().GetTaskAttachments(gomock.Any(), int64(10)).Return(nil, nil)
	repo.EXPECT().UpdateTaskIf(gomock.Any(), gomock.Any(), gomock.Any(), "WorkspaceID", "SortOrder").DoAndReturn(func(_ context.Context, m model.Task, _ func(model.Task) error, _ ...string) (model.Task, error) {
		written = m
		return m, nil
	})
	repo.EXPECT().UpdateToolCallsWorkspaceID(gomock.Any(), int64(10), int64(2)).Return(nil)
	repo.EXPECT().UpdateSlackTaskThreadWorkspaceID(gomock.Any(), int64(10), int64(2)).Return(nil)
	repo.EXPECT().DeleteTaskAgentSession(gomock.Any(), int64(10)).Return(nil)

	if _, err := c.MoveTask(context.Background(), entity.MoveTaskRequest{
		WorkspaceID: 1, TaskID: 10, DestinationWorkspaceID: 2, UserID: testUserIDStr, OnlyNotStarted: true,
	}); err != nil {
		t.Fatalf("moving a not started task failed: %v", err)
	}
	after := float64(time.Now().UnixMilli()) / 1000.0
	if written.WorkspaceID != 2 || written.SortOrder < before || written.SortOrder > after {
		t.Errorf("wrote workspace %d, sort order %v; want workspace 2 and a sort order between %v and %v, a new task's",
			written.WorkspaceID, written.SortOrder, before, after)
	}
	want := entity.CRUDEvent{Action: entity.ActionTaskMove, WorkspaceID: 2, FromWorkspaceID: 1, UserID: testUserID,
		ResourceType: entity.ResourceTask, ResourceID: 10, Actor: entity.ActorHuman}
	if len(events) != 1 || events[0].Action != want.Action || events[0].WorkspaceID != want.WorkspaceID ||
		events[0].FromWorkspaceID != want.FromWorkspaceID || events[0].ResourceID != want.ResourceID {
		t.Errorf("published %+v, want one event like %+v", events, want)
	}
}

// The supervisor moves only a task not started; any other is refused with
// why, before anything is written.
func TestMoveTask_OnlyNotStartedRefusesEveryOtherStatus(t *testing.T) {
	cases := map[string]string{
		"ongoing":   "only a not started task moves: this one is ongoing",
		"completed": "only a not started task moves: this one is completed",
		"rejected":  "only a not started task moves: this one is rejected",
		"blocked":   "only a not started task moves: this one is blocked, and its question or permission request stays with its workspace's agent",
		"cron":      "only a not started task moves: this one is scheduled",
	}
	for status, why := range cases {
		t.Run(status, func(t *testing.T) {
			e := newTestController(t)
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(2), testUserID).Return(model.Workspace{ID: 2, UserID: testUserID}, nil)
			e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 1, Status: status}, nil)

			_, err := e.controller.MoveTask(context.Background(), entity.MoveTaskRequest{
				WorkspaceID: 1, TaskID: 10, DestinationWorkspaceID: 2, UserID: testUserIDStr, OnlyNotStarted: true,
			})
			var refused *entity.MoveTaskError
			if !errors.As(err, &refused) || refused.Message != why {
				t.Errorf("moving a %s task answered %v, want the refusal %q", status, err, why)
			}
		})
	}
}

// A person may still move a task in any status from the web app.
func TestMoveTask_WithoutTheRuleMovesAStartedTask(t *testing.T) {
	e := newTestController(t)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(2), testUserID).Return(model.Workspace{ID: 2, UserID: testUserID}, nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 1, Status: "ongoing"}, nil)
	e.repo.EXPECT().GetTaskAttachments(gomock.Any(), int64(10)).Return(nil, nil)
	e.repo.EXPECT().UpdateTaskIf(gomock.Any(), gomock.Any(), gomock.Any(), "WorkspaceID", "SortOrder").Return(model.Task{ID: 10, WorkspaceID: 2, Status: "ongoing"}, nil)
	e.repo.EXPECT().UpdateToolCallsWorkspaceID(gomock.Any(), int64(10), int64(2)).Return(nil)
	e.repo.EXPECT().UpdateSlackTaskThreadWorkspaceID(gomock.Any(), int64(10), int64(2)).Return(nil)
	e.repo.EXPECT().DeleteTaskAgentSession(gomock.Any(), int64(10)).Return(nil)

	if _, err := e.controller.MoveTask(context.Background(), entity.MoveTaskRequest{
		WorkspaceID: 1, TaskID: 10, DestinationWorkspaceID: 2, UserID: testUserIDStr,
	}); err != nil {
		t.Fatalf("a person's move of an ongoing task failed: %v", err)
	}
}

// The workspace to move to is checked like the source: one of another
// account's is not found, and an archived one is refused saying which.
func TestMoveTask_RefusesAnArchivedOrForeignDestination(t *testing.T) {
	archived := time.Now()
	cases := []struct {
		name      string
		dest      model.Workspace
		destErr   error
		wantFound bool
		want      string
	}{
		{"another account's", model.Workspace{}, base.ErrNotFound, false, ""},
		{"archived", model.Workspace{ID: 2, UserID: testUserID, ArchivedAt: &archived}, nil, true, "the workspace to move it to is archived and read-only"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newTestController(t)
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(2), testUserID).Return(tc.dest, tc.destErr)

			_, err := e.controller.MoveTask(context.Background(), entity.MoveTaskRequest{
				WorkspaceID: 1, TaskID: 10, DestinationWorkspaceID: 2, UserID: testUserIDStr, OnlyNotStarted: true,
			})
			var refused *entity.MoveTaskError
			if !tc.wantFound {
				if !errors.Is(err, base.ErrNotFound) {
					t.Errorf("moving to %s workspace answered %v, want not found", tc.name, err)
				}
				return
			}
			if !errors.As(err, &refused) || refused.Message != tc.want {
				t.Errorf("moving to an %s workspace answered %v, want the refusal %q", tc.name, err, tc.want)
			}
		})
	}
}

func TestMoveTask_SameWorkspaceSaysSo(t *testing.T) {
	e := newTestController(t)
	_, err := e.controller.MoveTask(context.Background(), entity.MoveTaskRequest{
		WorkspaceID: 1, TaskID: 10, DestinationWorkspaceID: 1, UserID: testUserIDStr,
	})
	var refused *entity.MoveTaskError
	if !errors.As(err, &refused) || refused.Message != "the task is already in this workspace" {
		t.Errorf("moving a task to its own workspace answered %v, want the refusal", err)
	}
}

// A task read under the workspace it left answers where it is now, so an old
// link can follow it; anything else stays the not found it was.
func TestGetTask_UnderTheWorkspaceItLeftSaysWhereItIs(t *testing.T) {
	e := newTestController(t)
	e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{}, base.ErrNotFound)
	e.repo.EXPECT().SystemGetTask(gomock.Any(), int64(10)).Return(model.Task{ID: 10, WorkspaceID: 2, UserID: testUserID}, nil)

	_, err := e.controller.GetTask(context.Background(), entity.GetTaskRequest{WorkspaceID: 1, TaskID: 10, UserID: testUserIDStr})
	var moved *entity.TaskMovedError
	if !errors.As(err, &moved) || moved.WorkspaceID != 2 || !errors.Is(err, base.ErrNotFound) {
		t.Fatalf("GetTask answered %v, want a not found saying the task is in workspace 2", err)
	}
	if got, want := err.Error(), "the task moved to workspace "+monoflake.ID(2).String(); got != want {
		t.Errorf("the moved error reads %q, want %q, naming the workspace as an agent does", got, want)
	}
}

func TestGetTask_NotFoundStaysNotFound(t *testing.T) {
	cases := []struct {
		name  string
		found model.Task
		err   error
	}{
		{"no such task", model.Task{}, base.ErrNotFound},
		{"another account's task", model.Task{ID: 10, WorkspaceID: 2, UserID: testUserID + 1}, nil},
		{"in the workspace asked for", model.Task{ID: 10, WorkspaceID: 1, UserID: testUserID}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newTestController(t)
			e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{}, base.ErrNotFound)
			e.repo.EXPECT().SystemGetTask(gomock.Any(), int64(10)).Return(tc.found, tc.err)

			_, err := e.controller.GetTask(context.Background(), entity.GetTaskRequest{WorkspaceID: 1, TaskID: 10, UserID: testUserIDStr})
			var moved *entity.TaskMovedError
			if errors.As(err, &moved) || !errors.Is(err, base.ErrNotFound) {
				t.Errorf("GetTask answered %v, want the plain not found", err)
			}
		})
	}
}

// Only a not found is looked up again: a failed read is that failure.
func TestGetTask_AFailedReadIsNotLookedUp(t *testing.T) {
	e := newTestController(t)
	e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{}, fmt.Errorf("database unavailable"))

	_, err := e.controller.GetTask(context.Background(), entity.GetTaskRequest{WorkspaceID: 1, TaskID: 10, UserID: testUserIDStr})
	if err == nil || err.Error() != "database unavailable" {
		t.Errorf("GetTask answered %v, want the database's error", err)
	}
}
