// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
)

// A task made the agent's to start again is told, so a connection that had it
// is handed it again; a write that leaves it as it was is not.
func TestATaskThatStartsAgainIsTold(t *testing.T) {
	user := monoflake.ID(testUserID).String()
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
	} {
		t.Run(name, func(t *testing.T) {
			e := newTestController(t)
			var told [][2]int64
			e.controller.(*controller).handedBack = func(workspaceID, taskID int64) {
				told = append(told, [2]int64{workspaceID, taskID})
			}
			task := model.Task{ID: 10, WorkspaceID: 1, UserID: testUserID, Status: tc.status, Assignee: tc.assignee}
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil).AnyTimes()
			e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil).AnyTimes()
			written := func(_ context.Context, m model.Task, _ ...string) (model.Task, error) { return m, nil }
			e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(written).AnyTimes()
			e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(written).AnyTimes()

			if err := tc.write(e.controller); err != nil {
				t.Fatal(err)
			}

			if got := len(told) == 1 && told[0] == [2]int64{1, 10}; got != tc.told || len(told) > 1 {
				t.Errorf("told %v, want told: %v", told, tc.told)
			}
		})
	}
}
