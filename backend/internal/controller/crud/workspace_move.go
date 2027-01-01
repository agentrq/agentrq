// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	modelMapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/eventinstruction"
)

// MoveWorkspace gives a workspace of from's, with its forks, to the account
// to. by is the add-on that asks, for the audit line, and allowed its check,
// inside the change.
func (c *controller) MoveWorkspace(ctx context.Context, id, from, to int64, by string, allowed base.AccountCheck) error {
	if allowed == nil {
		return errNoCheck
	}
	m, err := c.repository.GetWorkspace(ctx, id, from)
	if err != nil {
		return err
	}
	switch {
	case m.ForkOfID != 0:
		return entity.ErrMoveFork
	case m.IsSupervisor():
		return entity.ErrMoveSupervisor
	case from == to:
		return entity.ErrMoveSameAccount
	}
	moved, err := c.repository.MoveWorkspace(ctx, id, from, to, allowed, func(taskID int64, body string) string {
		return eventinstruction.Without(body, monoflake.ID(taskID).String())
	})
	switch {
	case errors.Is(err, base.ErrAgentRunning):
		return entity.ErrMoveAgentRunning
	case errors.Is(err, base.ErrTasksWait):
		return entity.ErrMoveTasksWait
	case err != nil:
		return err
	}
	auditedFor(ctx, audit.WorkspaceMove, from).Str("addon", by).Str("workspace_id", monoflake.ID(id).String()).
		Str("to_account_id", monoflake.ID(to).String()).Int("forks", len(moved.WorkspaceIDs)-1).Msg("workspace moved to another account")
	// Moved already, so what follows is not the caller's to cut short.
	ctx = context.WithoutCancel(ctx)
	// Once the links are gone, so a token a link that stays shares is kept.
	if c.slackLinks != nil {
		for _, l := range moved.SlackLinks {
			c.slackLinks.EndReplaced(ctx, modelMapper.FromSlackWorkspaceLinkModelToSlackLinkEntity(l))
		}
	}
	// Open pages of both read their workspaces again, and the connections its
	// agents have end.
	for _, w := range moved.WorkspaceIDs {
		for _, account := range []int64{from, to} {
			c.emitEvent(ctx, entity.CRUDEvent{
				Action:       entity.ActionWorkspaceMove,
				WorkspaceID:  w,
				UserID:       account,
				ResourceType: entity.ResourceWorkspace,
				ResourceID:   w,
				Actor:        entity.ActorHuman,
				NotStored:    true,
			})
		}
	}
	return nil
}
