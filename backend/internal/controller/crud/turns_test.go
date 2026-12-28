// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

type endedTurns []string

func (e *endedTurns) EndTurn(_ context.Context, workspaceID int64, userID string, taskID int64) {
	*e = append(*e, fmt.Sprintf("%d/%s%d", workspaceID, userID, taskID))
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
