// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agenttask

import (
	"context"
	"errors"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// A task reads across a parent and its forks, whichever of them asks, and
// from nowhere else: not another workspace, nor another account.
func TestGetFamilyTaskReadsOnlyTheForkFamily(t *testing.T) {
	const sibling, stranger, other = int64(30), int64(40), int64(99)
	parent := model.Workspace{ID: memParent, UserID: memUser, Name: "api"}
	fork := model.Workspace{ID: memFork, UserID: memUser, Name: "api-fork001", ForkOfID: memParent}
	for name, tc := range map[string]struct {
		reader model.Workspace
		in     model.Workspace
		owner  int64
		found  bool
	}{
		"a fork reads its parent's":   {fork, parent, memUser, true},
		"a fork reads another fork's": {fork, model.Workspace{ID: sibling, UserID: memUser, Name: "api-fork002", ForkOfID: memParent}, memUser, true},
		"a parent reads its fork's":   {parent, fork, memUser, true},
		"another workspace's":         {fork, model.Workspace{ID: stranger, UserID: memUser, Name: "web"}, memUser, false},
		"a fork of another workspace": {fork, model.Workspace{ID: sibling, UserID: memUser, ForkOfID: stranger}, memUser, false},
		"another account's task":      {fork, parent, other, false},
		"another account's workspace": {fork, model.Workspace{ID: memParent, UserID: other}, memUser, false},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, tc.reader)
			ctx := context.Background()
			e.repo.EXPECT().SystemGetTask(ctx, int64(101)).Return(model.Task{ID: 101, WorkspaceID: tc.in.ID, UserID: tc.owner}, nil)
			e.repo.EXPECT().SystemGetWorkspace(ctx, tc.in.ID).Return(tc.in, nil).MaxTimes(1)
			if tc.found {
				e.repo.EXPECT().GetTask(ctx, tc.in.ID, int64(101), memUser).Return(model.Task{ID: 101, WorkspaceID: tc.in.ID, Body: "Do it.", Messages: []model.Message{{ID: 1, Text: "hi"}}}, nil)
			}

			got, workspace, err := e.c.GetFamilyTask(ctx, 101)
			if !tc.found {
				if !errors.Is(err, base.ErrNotFound) || got.ID != 0 || workspace != "" {
					t.Fatalf("got %+v in %q, %v; want not found", got, workspace, err)
				}
				return
			}
			if err != nil || got.Body != "Do it." || len(got.Messages) != 1 || workspace != tc.in.Name {
				t.Fatalf("got %+v in %q, %v", got, workspace, err)
			}
		})
	}
}

func TestGetFamilyTaskAnswersAFailedRead(t *testing.T) {
	parent := model.Workspace{ID: memParent, UserID: memUser}
	row := model.Task{ID: 101, WorkspaceID: memParent, UserID: memUser}
	for failing, name := range []string{"the row", "its workspace", "its thread"} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, model.Workspace{ID: memFork, UserID: memUser, ForkOfID: memParent})
			ctx := context.Background()
			errs := make([]error, 3)
			errs[failing] = errRepo
			e.repo.EXPECT().SystemGetTask(ctx, int64(101)).Return(row, errs[0])
			e.repo.EXPECT().SystemGetWorkspace(ctx, memParent).Return(parent, errs[1]).MaxTimes(1)
			e.repo.EXPECT().GetTask(ctx, memParent, int64(101), memUser).Return(row, errs[2]).MaxTimes(1)
			if got, _, err := e.c.GetFamilyTask(ctx, 101); !errors.Is(err, errRepo) || got.ID != 0 {
				t.Fatalf("got %+v, %v; want the failure", got, err)
			}
		})
	}
}

// A workspace that could not be read when its server started is read again:
// its family's tasks are there all the same.
func TestGetFamilyTaskReadsAgainAWorkspaceNotReadAtTheStart(t *testing.T) {
	ctx := context.Background()
	row := model.Task{ID: 101, WorkspaceID: memFork, UserID: memUser}
	for _, failed := range []error{nil, errRepo} {
		e := newEnv(t, model.Workspace{})
		e.repo.EXPECT().SystemGetTask(ctx, int64(101)).Return(row, nil)
		e.repo.EXPECT().SystemGetWorkspace(ctx, memParent).Return(model.Workspace{ID: memParent, UserID: memUser}, failed)
		if failed == nil {
			e.repo.EXPECT().SystemGetWorkspace(ctx, memFork).Return(model.Workspace{ID: memFork, UserID: memUser, ForkOfID: memParent}, nil)
			e.repo.EXPECT().GetTask(ctx, memFork, int64(101), memUser).Return(row, nil)
		}
		if got, _, err := e.c.GetFamilyTask(ctx, 101); !errors.Is(err, failed) || (failed == nil) != (got.ID == 101) {
			t.Errorf("after %v: got %+v, %v", failed, got, err)
		}
	}
}
