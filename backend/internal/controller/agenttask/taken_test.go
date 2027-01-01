// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agenttask

import (
	"cmp"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/golang/mock/gomock"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// A finished task was taken from its agent when its newest close was not made
// by an agent of this workspace.
func TestTaken(t *testing.T) {
	closed := func(id int64, to model.TaskState, by int64) model.TaskStateTransition {
		return model.TaskStateTransition{ID: id, ToState: to, ByWorkspaceID: by}
	}
	completed, rejected, ongoing := model.TaskStateCompleted, model.TaskStateRejected, model.TaskStateOngoing
	for name, c := range map[string]struct {
		status        string
		rows          []model.TaskStateTransition
		taskErr, read error
		closing       int64
	}{
		"open":                       {status: "ongoing"},
		"not there":                  {status: "rejected", taskErr: errRepo},
		"history away":               {status: "rejected", read: errRepo},
		"no history":                 {status: "completed"},
		"rejected by a person":       {status: "rejected", rows: []model.TaskStateTransition{closed(1, rejected, 0)}, closing: 1},
		"by the supervisor":          {status: "completed", rows: []model.TaskStateTransition{closed(2, completed, memFork)}, closing: 2},
		"by its own agent":           {status: "completed", rows: []model.TaskStateTransition{closed(3, completed, memParent)}},
		"its own agent came last":    {status: "completed", rows: []model.TaskStateTransition{closed(4, rejected, 0), closed(5, completed, memParent)}},
		"later moves are no close":   {status: "completed", rows: []model.TaskStateTransition{closed(6, completed, 0), closed(7, ongoing, 0)}, closing: 6},
		"closed again by a person":   {status: "rejected", rows: []model.TaskStateTransition{closed(8, completed, memParent), closed(9, rejected, 0)}, closing: 9},
		"last written, clocks apart": {status: "rejected", rows: []model.TaskStateTransition{closed(11, rejected, 0), closed(10, completed, memParent)}, closing: 11},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, model.Workspace{ID: memParent, UserID: memUser})
			e.repo.EXPECT().GetTaskRow(gomock.Any(), memParent, int64(7), memUser).Return(model.Task{ID: 7, Status: c.status}, c.taskErr)
			e.repo.EXPECT().ListTaskStateTransitions(gomock.Any(), int64(7)).Return(c.rows, c.read).MaxTimes(1)
			closing, status, err := e.c.Taken(context.Background(), 7)
			want := ""
			if c.closing != 0 {
				want = c.status
			}
			if closing != c.closing || status != want || !errors.Is(err, cmp.Or(c.taskErr, c.read)) {
				t.Errorf("Taken = %d %q %v, want %d %q", closing, status, err, c.closing, want)
			}
		})
	}
}

var errAway = errors.New("away")

// A task of the account's that is not in the workspace was moved out of it,
// whatever its status; one deleted is in none.
func TestTakenOfATaskNotHere(t *testing.T) {
	for name, c := range map[string]struct {
		owner   error
		closing int64
		status  string
	}{
		"moved":   {closing: 1, status: entity.TakenMoved},
		"deleted": {owner: base.ErrNotFound},
		"unread":  {owner: errAway},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, model.Workspace{ID: memParent, UserID: memUser})
			e.repo.EXPECT().GetTaskRow(gomock.Any(), memParent, int64(7), memUser).Return(model.Task{}, base.ErrNotFound)
			e.repo.EXPECT().CheckTaskOwner(gomock.Any(), int64(7), memUser).Return(c.owner)
			if c.owner == nil {
				e.repo.EXPECT().ListTaskStateTransitions(gomock.Any(), int64(7)).Return(nil, nil)
			}
			closing, status, err := e.c.Taken(context.Background(), 7)
			if closing != c.closing || status != c.status || (err == nil) != (c.closing != 0) || c.owner == errAway && !errors.Is(err, errAway) {
				t.Errorf("Taken = %d %q %v, want %d %q", closing, status, err, c.closing, c.status)
			}
		})
	}
}

// Whose close it was is the repository's to say, under the row's lock.
func TestAnAgentCannotReopenWhatAPersonClosed(t *testing.T) {
	e := newEnv(t, model.Workspace{ID: memParent, UserID: memUser})
	e.repo.EXPECT().GetTaskRow(gomock.Any(), memParent, int64(7), memUser).Return(model.Task{ID: 7, Status: "rejected"}, nil)
	e.repo.EXPECT().UpdateTaskByAgent(gomock.Any(), gomock.Any(), "Status").Return(model.Task{}, &base.TaskClosedError{Status: "rejected"})
	if _, err := e.c.SetStatus(context.Background(), 7, "ongoing"); err == nil || !strings.Contains(err.Error(), "the user rejected this task") {
		t.Errorf("SetStatus = %v", err)
	}
}

// One an agent of the workspace it was in had completed took nothing from that
// agent: no closing. A move takes the history with it, so the close reads as
// one of the workspace the task is in now.
func TestTakenOfAMovedTaskItsAgentClosed(t *testing.T) {
	closed := model.TaskStateTransition{ID: 2, WorkspaceID: 9, ByWorkspaceID: 9, ToState: model.TaskStateCompleted}
	byAPerson := closed
	byAPerson.ByWorkspaceID = 0
	for name, c := range map[string]struct {
		rows    []model.TaskStateTransition
		unread  error
		closing int64
	}{
		"by its agent":     {rows: []model.TaskStateTransition{closed, {ID: 1, WorkspaceID: 9, ToState: model.TaskStateOngoing}}},
		"by a person":      {rows: []model.TaskStateTransition{byAPerson}, closing: 1},
		"taken up again":   {rows: []model.TaskStateTransition{closed, {ID: 3, WorkspaceID: 9, ByWorkspaceID: 9, ToState: model.TaskStateOngoing}}, closing: 1},
		"history not read": {unread: errAway},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, model.Workspace{ID: memParent, UserID: memUser})
			e.repo.EXPECT().GetTaskRow(gomock.Any(), memParent, int64(7), memUser).Return(model.Task{}, base.ErrNotFound)
			e.repo.EXPECT().CheckTaskOwner(gomock.Any(), int64(7), memUser).Return(nil)
			e.repo.EXPECT().ListTaskStateTransitions(gomock.Any(), int64(7)).Return(c.rows, c.unread)
			closing, status, err := e.c.Taken(context.Background(), 7)
			want := entity.TakenMoved
			if c.unread != nil {
				want = ""
			}
			if closing != c.closing || status != want || !errors.Is(err, c.unread) {
				t.Errorf("Taken = %d %q %v, want %d %q", closing, status, err, c.closing, want)
			}
		})
	}
}
