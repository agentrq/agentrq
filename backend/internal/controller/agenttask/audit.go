// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agenttask

import (
	"context"

	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"

	"github.com/agentrq/agentrq/backend/audit"
)

// audited starts the audit line of a write the workspace's agent made to a
// task: as the client the MCP server put in ctx, or, with none (an agent
// reached another way), as the agent, for the workspace's owner. Ids only.
func (c Controller) audited(ctx context.Context, a audit.Action, taskID int64) *zerolog.Event {
	var e *zerolog.Event
	if _, ok := audit.ClientFromContext(ctx); ok {
		e = audit.SuccessFromContext(ctx, a)
	} else {
		e = audit.Success(a, audit.ActorAgent, audit.RequestSourceInternal).Str("user_id", c.owner)
	}
	return e.Str("workspace_id", monoflake.ID(c.workspaceID).String()).Str("task_id", monoflake.ID(taskID).String())
}
