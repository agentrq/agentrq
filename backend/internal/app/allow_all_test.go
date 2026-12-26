// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"slices"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

type fakeServers struct{ allowed, left [][2]int64 }

func (f *fakeServers) AllowOutstandingRequests(_ context.Context, workspaceID, taskID int64) int {
	f.allowed = append(f.allowed, [2]int64{workspaceID, taskID})
	return 0
}

func (f *fakeServers) LeaveRequestsToHuman(_ context.Context, workspaceID, taskID int64) {
	f.left = append(f.left, [2]int64{workspaceID, taskID})
}

func TestAllowWhenAllowAll(t *testing.T) {
	servers := &fakeServers{}
	allowWhenAllowAll(context.Background(), servers, entity.CRUDEvent{Action: entity.ActionTaskUpdate, WorkspaceID: 1, ResourceID: 3})
	allowWhenAllowAll(context.Background(), servers, entity.CRUDEvent{Action: entity.ActionTaskCreate, WorkspaceID: 1, ResourceID: 4})
	allowWhenAllowAll(context.Background(), servers, entity.CRUDEvent{Action: entity.ActionTaskAllowAllCommandsToggle, WorkspaceID: 1, ResourceID: 2})

	if !slices.Equal(servers.allowed, [][2]int64{{1, 2}}) {
		t.Errorf("allowed %v, want only the toggled task 2 of workspace 1", servers.allowed)
	}
	if !slices.Equal(servers.left, [][2]int64{{1, 3}}) {
		t.Errorf("left to the human %v, want only the updated task 3 of workspace 1", servers.left)
	}
}
