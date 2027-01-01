// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agenttask

import (
	"context"
	"testing"

	"github.com/golang/mock/gomock"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// A status is written only over the one it was decided on: a change made
// meanwhile is read again and ruled on.
func TestSetStatusOverAChangedTask(t *testing.T) {
	row := func(status string) model.Task { return model.Task{ID: 101, WorkspaceID: memParent, Status: status} }
	write := func(e env, from string, err error) *gomock.Call {
		return e.repo.EXPECT().UpdateTaskByAgent(gomock.Any(), gomock.Any(), "Status").DoAndReturn(func(_ context.Context, m model.Task, _ ...string) (model.Task, error) {
			if m.IfStatus != from {
				t.Errorf("written over %q, want %q", m.IfStatus, from)
			}
			return m, err
		})
	}
	read := func(e env, status string) *gomock.Call {
		return e.repo.EXPECT().GetTaskRow(gomock.Any(), memParent, int64(101), memUser).Return(row(status), nil)
	}

	t.Run("read again and written", func(t *testing.T) {
		e := newEnv(t, model.Workspace{})
		gomock.InOrder(
			read(e, "ongoing"), write(e, "ongoing", base.ErrVersionConflict),
			read(e, "blocked"), write(e, "blocked", nil),
		)
		if got, err := e.c.SetStatus(context.Background(), 101, "completed"); err != nil || got.Status != "completed" {
			t.Fatalf("got %q, %v", got.Status, err)
		}
	})

	t.Run("given up on a task that keeps changing", func(t *testing.T) {
		e := newEnv(t, model.Workspace{})
		read(e, "ongoing").Times(statusTries)
		write(e, "ongoing", base.ErrVersionConflict).Times(statusTries)
		if _, err := e.c.SetStatus(context.Background(), 101, "completed"); err != base.ErrVersionConflict {
			t.Fatalf("got %v", err)
		}
	})

	// So does one the person closed first, which the write refuses as such.
	t.Run("closed while writing", func(t *testing.T) {
		e := newEnv(t, model.Workspace{})
		gomock.InOrder(
			read(e, "notstarted"),
			write(e, "notstarted", &base.TaskClosedError{Status: "rejected"}),
			read(e, "rejected"),
		)
		got, err := e.c.SetStatus(entity.WithStatusFrom(context.Background(), "notstarted"), 101, "ongoing")
		if err != nil || got.Status != "rejected" || len(e.actions()) != 0 {
			t.Fatalf("got %q, %v, published %v", got.Status, err, e.actions())
		}
	})

	// A change meant for a task still as it was leaves a changed one alone.
	for name, stored := range map[string][]string{"changed before": {"rejected"}, "changed while writing": {"notstarted", "rejected"}} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, model.Workspace{})
			read(e, stored[0])
			if len(stored) > 1 {
				write(e, "notstarted", base.ErrVersionConflict)
				read(e, stored[1])
			}
			got, err := e.c.SetStatus(entity.WithStatusFrom(context.Background(), "notstarted"), 101, "ongoing")
			if err != nil || got.Status != "rejected" || len(e.actions()) != 0 {
				t.Fatalf("got %q, %v, published %v", got.Status, err, e.actions())
			}
		})
	}
}
