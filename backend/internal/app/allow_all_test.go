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

type fakeRechecker struct {
	allowed   [][2]int64
	rechecked []int64
}

func (f *fakeRechecker) AllowOutstandingRequests(_ context.Context, workspaceID, taskID int64) int {
	f.allowed = append(f.allowed, [2]int64{workspaceID, taskID})
	return 0
}

func (f *fakeRechecker) RecheckRequests(_ context.Context, workspaceID int64) {
	f.rechecked = append(f.rechecked, workspaceID)
}

func TestAllowWhenAllowAll(t *testing.T) {
	servers := &fakeRechecker{}
	for id, event := range []entity.CRUDEvent{
		{Action: entity.ActionTaskUpdate},
		{Action: entity.ActionTaskAllowAllCommandsToggle},
		{Action: entity.ActionTaskUpdate, StatusChanged: true},
	} {
		event.WorkspaceID, event.ResourceID = 1, int64(id)
		allowWhenAllowAll(context.Background(), servers, event)
	}
	if !slices.Equal(servers.allowed, [][2]int64{{1, 1}}) || !slices.Equal(servers.rechecked, []int64{1}) {
		t.Fatalf("allowed %v and rechecked %v, want the toggled task 1, and the workspace once for the changed one", servers.allowed, servers.rechecked)
	}
}
