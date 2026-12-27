// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agenttask

import (
	"cmp"
	"context"
	"errors"
	"testing"

	"github.com/golang/mock/gomock"

	"github.com/agentrq/agentrq/backend/internal/data/model"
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

// A task a person closed is moved by its agent no more: it would read as no
// longer taken from it.
func TestAnAgentCannotReopenWhatAPersonClosed(t *testing.T) {
	for name, c := range map[string]struct {
		by   int64
		read error
		to   string
	}{
		"opened again":        {to: "ongoing"},
		"closed as its own":   {to: "completed"},
		"history away":        {to: "ongoing", read: errRepo},
		"its own close opens": {by: memParent, to: "ongoing"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, model.Workspace{ID: memParent, UserID: memUser})
			e.repo.EXPECT().GetTaskRow(gomock.Any(), memParent, int64(7), memUser).Return(model.Task{ID: 7, Status: "rejected"}, nil).Times(2)
			e.repo.EXPECT().ListTaskStateTransitions(gomock.Any(), int64(7)).Return([]model.TaskStateTransition{{ID: 1, ToState: model.TaskStateRejected, ByWorkspaceID: c.by}}, c.read)
			allowed := c.by == memParent
			if allowed {
				e.repo.EXPECT().UpdateTaskByAgent(gomock.Any(), gomock.Any(), "Status").Return(model.Task{ID: 7, Status: c.to}, nil)
			}
			_, err := e.c.SetStatus(context.Background(), 7, c.to)
			if allowed != (err == nil) || c.read != nil && !errors.Is(err, c.read) {
				t.Errorf("SetStatus = %v", err)
			}
		})
	}
}
