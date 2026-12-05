// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/mustafaturan/monoflake"
)

// mcpWorkspace reads the workspace an MCP server is being built for, and
// returns it with the account it belongs to and the workspace whose memory,
// skills, site shares and attachment files it uses — its parent, for a fork.
// A fork's parent never changes, so this is resolved once per server. A
// workspace that cannot be read is taken to be userID's, and its own.
func mcpWorkspace(ctx context.Context, repo base.Repository, workspaceID int64, userID string) (model.Workspace, string, int64) {
	w, err := repo.SystemGetWorkspace(ctx, workspaceID)
	if err != nil {
		return w, userID, workspaceID
	}
	return w, monoflake.ID(w.UserID).String(), w.ContentID()
}
