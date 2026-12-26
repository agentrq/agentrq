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

type allowerFunc func(workspaceID, taskID int64)

func (f allowerFunc) AllowOutstandingRequests(_ context.Context, workspaceID, taskID int64) int {
	f(workspaceID, taskID)
	return 0
}

func TestAllowWhenAllowAll(t *testing.T) {
	var asked [][2]int64
	servers := allowerFunc(func(w, task int64) { asked = append(asked, [2]int64{w, task}) })

	allowWhenAllowAll(context.Background(), servers, entity.CRUDEvent{Action: entity.ActionTaskUpdate, WorkspaceID: 1, ResourceID: 2})
	allowWhenAllowAll(context.Background(), servers, entity.CRUDEvent{Action: entity.ActionTaskAllowAllCommandsToggle, WorkspaceID: 1, ResourceID: 2})

	if !slices.Equal(asked, [][2]int64{{1, 2}}) {
		t.Fatalf("asked %v, want only the toggled task 2 of workspace 1", asked)
	}
}
