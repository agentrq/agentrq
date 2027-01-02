// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// A workspace with no server has room, is offered nothing, and has no turn to
// close; one with a server answers for itself.
func TestManager_ForATaskGivenAFork(t *testing.T) {
	ctx := context.Background()
	none := NewManager(func(int64, string) *WorkspaceServer { return nil })
	if !none.HasRoomFor(ctx, 1, "u", 42) {
		t.Error("no server, no room")
	}
	none.HoldTask(1, "u", 42)()
	none.OfferNextTask(ctx, 1, "u")
	none.CloseMovedTurn(ctx, 1, 2, "u", nil)
	none.CloseMovedTurn(ctx, 1, 2, "u", &agentlink.CutTurn{TaskID: 42})

	busy := NewManager(func(id int64, user string) *WorkspaceServer {
		return &WorkspaceServer{workspaceID: id, userID: user, listTasks: func(context.Context, ListTasksFilter) ([]entity.Task, error) {
			return []entity.Task{{ID: 43}}, nil
		}}
	})
	if busy.HasRoomFor(ctx, 1, "u", 42) {
		t.Error("room beside another ongoing task")
	}
	busy.OfferNextTask(ctx, 1, "u") // no poller yet: nothing to offer from
	release := busy.HoldTask(1, "u", 42)
	if !busy.Get(1, "u").leaving.has(42) {
		t.Error("the task is not held in its workspace")
	}
	release()
}

// A turn cut off as its task moved is closed where the task now is, but for
// one an agent of the workspace it left is still on.
func TestManager_CloseMovedTurn(t *testing.T) {
	for _, running := range []bool{false, true} {
		m := newMoving(t)
		m.says(2, -8, "agent", footer)
		from := newMoving(t).ps
		from.AttachAgentLink(&queuedLink{fakeLink: &fakeLink{id: "acp1:left"}, runs: running})
		mgr := NewManager(func(id int64, _ string) *WorkspaceServer {
			if id == 1 {
				return from
			}
			return m.ps
		})
		mgr.CloseMovedTurn(context.Background(), 1, 2, m.ps.userID, &m.turn)
		if ended := m.card(t, 2)["turnStartedAt"] == nil; ended == running {
			t.Errorf("still run by the agent it left: %v; its footer ended: %v", running, ended)
		}
	}
}
