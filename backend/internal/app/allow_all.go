// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// outstandingAllower is the MCP manager, as allowWhenAllowAll uses it.
type outstandingAllower interface {
	AllowOutstandingRequests(ctx context.Context, workspaceID, taskID int64) int
	LeaveRequestsToHuman(ctx context.Context, workspaceID, taskID int64)
}

// allowWhenAllowAll answers what a task is waiting on when allow-all is
// switched for it, from REST or CoreMCP alike: the server reads the task and
// allows only when the switch went on. What waits on a task the human takes over
// is left to them.
func allowWhenAllowAll(ctx context.Context, servers outstandingAllower, event entity.CRUDEvent) {
	switch event.Action {
	case entity.ActionTaskAllowAllCommandsToggle:
		servers.AllowOutstandingRequests(ctx, event.WorkspaceID, event.ResourceID)
	case entity.ActionTaskUpdate:
		servers.LeaveRequestsToHuman(ctx, event.WorkspaceID, event.ResourceID)
	}
}
