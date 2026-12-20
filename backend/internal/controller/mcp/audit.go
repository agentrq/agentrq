// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"

	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"

	"github.com/agentrq/agentrq/backend/audit"
)

// audited starts the audit line of a write this server made on a task, as
// the client ctx carries; with none (a verdict a rule gave, a native agent
// link), as the server's, for the workspace's owner. Ids only: never a
// tool's arguments, an answer's content or a rule built from them.
func (ps *WorkspaceServer) audited(ctx context.Context, a audit.Action, taskID int64) *zerolog.Event {
	e := audit.SuccessFromContext(ctx, a)
	if _, ok := audit.ClientFromContext(ctx); !ok {
		e = e.Str("user_id", ps.userID)
	}
	return e.Str("workspace_id", monoflake.ID(ps.workspaceID).String()).Str("task_id", monoflake.ID(taskID).String())
}
