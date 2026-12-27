// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
)

// A task made the agent's to start again is told, so a connection that had it
// is handed it again; a write that leaves it as it was is not.
func TestATaskThatStartsAgainIsTold(t *testing.T) {
	user := monoflake.ID(testUserID).String()
	edit := func(req entity.UpdateScheduledTaskRequest) func(Controller) error {
		req.WorkspaceID, req.TaskID, req.UserID = 1, 10, user
		req.KeepRunSettings = false
		req.Keep.Choice, req.Keep.ClearContext, req.Keep.AllowAllCommands = true, true, true
		return func(c Controller) error {
			_, err := c.UpdateScheduledTask(context.Background(), req)
			return err
		}
	}
	for name, tc := range map[string]struct {
		status, assignee string
		write            func(c Controller) error
		told             bool
	}{
		"set back": {status: "blocked", assignee: "agent", told: true, write: func(c Controller) error {
			_, err := c.UpdateTaskStatus(context.Background(), entity.UpdateTaskStatusRequest{WorkspaceID: 1, TaskID: 10, UserID: user, Status: "notstarted"})
			return err
		}},
		"stopped": {status: "notstarted", assignee: "agent", write: func(c Controller) error {
			_, err := c.UpdateTaskStatus(context.Background(), entity.UpdateTaskStatusRequest{WorkspaceID: 1, TaskID: 10, UserID: user, Status: "blocked"})
			return err
		}},
		"given back": {status: "notstarted", assignee: "human", told: true, write: func(c Controller) error {
			_, err := c.UpdateTaskAssignee(context.Background(), entity.UpdateTaskAssigneeRequest{WorkspaceID: 1, TaskID: 10, UserID: user, Assignee: "agent"})
			return err
		}},
		"the agent's already": {status: "notstarted", assignee: "agent", write: func(c Controller) error {
			_, err := c.UpdateTaskAssignee(context.Background(), entity.UpdateTaskAssigneeRequest{WorkspaceID: 1, TaskID: 10, UserID: user, Assignee: "agent"})
			return err
		}},
		"given back in the form": {status: "notstarted", assignee: "human", told: true, write: edit(entity.UpdateScheduledTaskRequest{Title: "t", Assignee: "agent"})},
		"a new body in the form": {status: "notstarted", assignee: "agent", told: true, write: edit(entity.UpdateScheduledTaskRequest{Title: "t", Body: "new", Assignee: "agent"})},
		"the form as it was":     {status: "notstarted", assignee: "agent", write: edit(entity.UpdateScheduledTaskRequest{Title: "t", Assignee: "agent"})},
		"a new body": {status: "notstarted", assignee: "agent", told: true, write: func(c Controller) error {
			_, err := c.UpdateTaskBody(context.Background(), entity.UpdateTaskBodyRequest{WorkspaceID: 1, TaskID: 10, UserID: user, Body: "new"})
			return err
		}},
		"the same body": {status: "notstarted", assignee: "agent", write: func(c Controller) error {
			_, err := c.UpdateTaskBody(context.Background(), entity.UpdateTaskBodyRequest{WorkspaceID: 1, TaskID: 10, UserID: user})
			return err
		}},
		"a new title": {status: "notstarted", assignee: "agent", told: true, write: func(c Controller) error {
			_, err := c.UpdateTaskTitle(context.Background(), entity.UpdateTaskTitleRequest{WorkspaceID: 1, TaskID: 10, UserID: user, Title: "another"})
			return err
		}},
		"moved away": {status: "notstarted", assignee: "agent", told: true, write: func(c Controller) error {
			_, err := c.MoveTask(context.Background(), entity.MoveTaskRequest{WorkspaceID: 1, DestinationWorkspaceID: 2, TaskID: 10, UserID: user})
			return err
		}},
	} {
		t.Run(name, func(t *testing.T) {
			e := newTestController(t)
			var told [][2]int64
			e.controller.(*controller).handAgain = func(workspaceID, taskID int64) {
				told = append(told, [2]int64{workspaceID, taskID})
			}
			task := model.Task{ID: 10, WorkspaceID: 1, UserID: testUserID, Status: tc.status, Assignee: tc.assignee, Title: "t", CreatedAt: time.Now()}
			e.repo.EXPECT().GetWorkspace(gomock.Any(), gomock.Any(), testUserID).Return(activeWorkspace(), nil).AnyTimes()
			e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil).AnyTimes()
			written := func(_ context.Context, m model.Task, _ ...string) (model.Task, error) { return m, nil }

			e.repo.EXPECT().GetTaskAgentSession(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(model.TaskAgentSession{}, base.ErrNotFound).AnyTimes()
			e.repo.EXPECT().DeleteTaskAgentSession(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
			e.repo.EXPECT().UpdateToolCallsWorkspaceID(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
			e.repo.EXPECT().UpdateSlackTaskThreadWorkspaceID(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
			// The writes name different numbers of columns.
			for n := range 12 {
				columns := make([]any, n+1)
				for i := range columns {
					columns[i] = gomock.Any()
				}
				e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), columns...).DoAndReturn(written).AnyTimes()
			}

			if err := tc.write(e.controller); err != nil {
				t.Fatal(err)
			}

			if got := len(told) == 1 && told[0] == [2]int64{1, 10}; got != tc.told || len(told) > 1 {
				t.Errorf("told %v, want told: %v", told, tc.told)
			}
		})
	}
}
