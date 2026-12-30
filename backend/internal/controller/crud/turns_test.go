// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

type endedTurns []string

func (e *endedTurns) EndTurn(_ context.Context, workspaceID int64, userID string, taskID int64) {
	*e = append(*e, fmt.Sprintf("%d/%s%d", workspaceID, userID, taskID))
}

// An agent here cannot be stopped.
func (e *endedTurns) EndMovedTurn(_ context.Context, workspaceID int64, userID string, taskID int64) bool {
	*e = append(*e, fmt.Sprintf("moved %d/%s%d", workspaceID, userID, taskID))
	return true
}

func (e *endedTurns) TaskGoing(workspaceID int64, t entity.Task) {
	*e = append(*e, fmt.Sprintf("going %d/%d %s", workspaceID, t.ID, t.Status))
}

func (e *endedTurns) EndWorkspaceTurns(_ context.Context, workspaceID int64, userID string) {
	*e = append(*e, fmt.Sprintf("%d/%s", workspaceID, userID))
}

// A person who closes a task, or archives its workspace, ends the turns there.
func TestAPersonsCloseEndsTurns(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		status  string
		changed bool
		want    []string
	}{
		{"rejected", true, []string{"1/" + monoflake.ID(testUserID).String() + "10"}},
		{"completed", true, []string{"1/" + monoflake.ID(testUserID).String() + "10"}},
		{"completed", false, nil},
		{"notstarted", true, nil},
	} {
		t.Run(fmt.Sprint(c.status, " changed=", c.changed), func(t *testing.T) {
			e := newTestController(t)
			var got endedTurns
			e.controller.(*controller).turns = &got
			updated := model.Task{ID: 10, WorkspaceID: 1, UserID: testUserID, Status: c.status, StatusChanged: c.changed}
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
			e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 1, Status: "blocked"}, nil)
			e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), "Status").Return(updated, nil)
			if _, err := e.controller.UpdateTaskStatus(ctx, entity.UpdateTaskStatusRequest{WorkspaceID: 1, TaskID: 10, Status: c.status, UserID: testUserIDStr}); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("ended %v, want %v", got, c.want)
			}
		})
	}
	t.Run("a reject", func(t *testing.T) {
		e := newTestController(t)
		var got endedTurns
		e.controller.(*controller).turns = &got
		updated := model.Task{ID: 10, WorkspaceID: 1, UserID: testUserID, Status: "rejected", StatusChanged: true}
		e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
		e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 1, Status: "notstarted"}, nil)
		e.idgen.EXPECT().NextID().Return(int64(100))
		e.repo.EXPECT().DecideTask(gomock.Any(), gomock.Any(), gomock.Any(), "Status").Return(updated, nil)
		e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(updated, nil)
		if _, err := e.controller.RespondToTask(ctx, entity.RespondToTaskRequest{WorkspaceID: 1, TaskID: 10, Action: "reject", UserID: testUserIDStr}); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, endedTurns{"1/" + monoflake.ID(testUserID).String() + "10"}) {
			t.Errorf("ended %v", got)
		}
	})
	t.Run("an archive", func(t *testing.T) {
		e := newTestController(t)
		var got endedTurns
		e.controller.(*controller).turns = &got
		e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
		e.repo.EXPECT().CountForks(gomock.Any(), int64(1), testUserID).Return(int64(0), nil)
		e.repo.EXPECT().ArchiveWorkspace(gomock.Any(), gomock.Any()).Return(model.Workspace{ID: 1}, nil)
		if err := e.controller.ArchiveWorkspace(ctx, entity.ArchiveWorkspaceRequest{ID: 1, UserID: testUserIDStr}); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, endedTurns{"1/" + testUserIDStr}) {
			t.Errorf("ended %v", got)
		}
	})
}

// A task whose turn cannot be read stays where it is: moved, nobody would know
// of the turn to end.
func TestATaskWhoseTurnCannotBeReadIsNotMoved(t *testing.T) {
	e := newTestController(t)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(2), testUserID).Return(model.Workspace{ID: 2, UserID: testUserID}, nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 1, UserID: testUserID, Status: "ongoing", Assignee: "agent"}, nil)
	e.repo.EXPECT().GetTaskAgentSession(gomock.Any(), int64(10), int64(1), testUserID).Return(model.TaskAgentSession{}, errFollowUpDBDown)
	if _, err := e.controller.MoveTask(context.Background(), entity.MoveTaskRequest{WorkspaceID: 1, TaskID: 10, DestinationWorkspaceID: 2, UserID: testUserIDStr}); !errors.Is(err, errFollowUpDBDown) {
		t.Errorf("err = %v, want the failure", err)
	}
}

// Moving a task ends its turn where it was. An ongoing one is not started where
// it now is, and its move says when the old agent may still be on it.
func TestMovingATaskEndsItsTurn(t *testing.T) {
	for _, c := range []struct {
		status, assignee string
		restarted        bool
	}{
		{"ongoing", "agent", true},
		{"ongoing", "human", false},
		{"blocked", "agent", false},
	} {
		t.Run(c.status+" "+c.assignee, func(t *testing.T) {
			e := newTestController(t)
			var got endedTurns
			e.controller.(*controller).turns = &got
			events := publishedBy(t, e)
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(2), testUserID).Return(model.Workspace{ID: 2, UserID: testUserID}, nil)
			e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 1, UserID: testUserID, Status: c.status, Assignee: c.assignee}, nil)
			e.repo.EXPECT().GetTaskAgentSession(gomock.Any(), int64(10), int64(1), testUserID).Return(model.TaskAgentSession{}, base.ErrNotFound)
			e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), "WorkspaceID", base.RestartIfOngoing).DoAndReturn(func(_ context.Context, m model.Task, _ ...string) (model.Task, error) {
				if len(got) != 1 {
					t.Errorf("told %v before the move, want that the task is going", got)
				}
				if c.restarted { // as the row is written
					m.Status = "notstarted"
				}
				m.StatusChanged = c.restarted
				return m, nil
			})
			e.repo.EXPECT().UpdateToolCallsWorkspaceID(gomock.Any(), int64(10), int64(2)).Return(nil)
			e.repo.EXPECT().UpdateSlackTaskThreadWorkspaceID(gomock.Any(), int64(10), int64(2)).Return(nil)

			res, err := e.controller.MoveTask(context.Background(), entity.MoveTaskRequest{WorkspaceID: 1, TaskID: 10, DestinationWorkspaceID: 2, UserID: testUserIDStr})
			if err != nil {
				t.Fatal(err)
			}
			if res.Restarted != c.restarted || res.TurnGoesOn != c.restarted {
				t.Errorf("restarted %v, goes on %v; want both %v", res.Restarted, res.TurnGoesOn, c.restarted)
			}
			if !slices.Equal(got, endedTurns{"going 1/10 " + c.status, "moved 1/" + testUserIDStr + "10"}) {
				t.Errorf("ended %v", got)
			}
			if i := slices.IndexFunc(*events, func(ev entity.CRUDEvent) bool { return ev.Action == entity.ActionTaskUpdate }); i < 0 || (*events)[i].StatusChanged != c.restarted {
				t.Errorf("told %+v", *events)
			}
		})
	}
}

// A delete is told of before it is made, and is not made when the task cannot be
// read.
func TestDeletingATaskIsToldOfFirst(t *testing.T) {
	for _, fails := range []error{nil, errDBDown} {
		e := newTestController(t)
		var got endedTurns
		e.controller.(*controller).turns = &got
		e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
		e.repo.EXPECT().ListPanoDocIDsOfTask(gomock.Any(), testUserID, int64(10)).Return(nil, nil)
		e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 1, Status: "ongoing"}, fails)
		if fails == nil {
			e.repo.EXPECT().DeleteTask(gomock.Any(), int64(1), int64(10), testUserID).DoAndReturn(func(context.Context, int64, int64, int64) ([]model.TaskAttachment, error) {
				if !slices.Equal(got, endedTurns{"going 1/10 ongoing"}) {
					t.Errorf("told %v before the delete, want that the task is going", got)
				}
				return nil, nil
			})
		}
		_, err := e.controller.DeleteTask(context.Background(), entity.DeleteTaskRequest{WorkspaceID: 1, TaskID: 10, UserID: testUserIDStr})
		if !errors.Is(err, fails) {
			t.Errorf("DeleteTask = %v, want %v", err, fails)
		}
	}
}
