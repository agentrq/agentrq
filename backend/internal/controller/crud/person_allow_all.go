// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// refuseAllowAll refuses the account-wide MCP server to turn on allow-all for
// a task, or for what makes tasks, in a supervisor workspace or a fork of one:
// that is the person's, in the app. Any other request, and any other
// workspace, passes. Call it only for a change that turns it on.
func (c *controller) refuseAllowAll(ctx context.Context, workspaceID, userID int64) error {
	if !entity.ByAccountServer(ctx) {
		return nil
	}
	refused, err := c.repository.PersonSetsAllowAll(ctx, workspaceID, userID)
	if err != nil {
		return err
	}
	if refused {
		return entity.ErrPersonSetsAllowAll
	}
	return nil
}

// actorOf is who makes the change ctx carries: an agent through the
// account-wide MCP server, else a person.
func actorOf(ctx context.Context) entity.Actor {
	if entity.ByAccountServer(ctx) {
		return entity.ActorAgent
	}
	return entity.ActorHuman
}
