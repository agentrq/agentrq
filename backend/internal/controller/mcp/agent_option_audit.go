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

// auditAgentOption starts the audit line of a switch asked of a connected
// agent. The option's id is the agent's own vocabulary (a model, a mode, a
// level), not content. The workspace's account is named when ctx's client
// names none.
func (ps *WorkspaceServer) auditAgentOption(ctx context.Context, a audit.Action, sessionID string) *zerolog.Event {
	e := audit.SuccessFromContext(ctx, a)
	if c, ok := audit.ClientFromContext(ctx); !ok || c.UserID == "" {
		e = e.Str("user_id", ps.userID)
	}
	return e.Str("workspace_id", monoflake.ID(ps.workspaceID).String()).Str("session_id", sessionID)
}
