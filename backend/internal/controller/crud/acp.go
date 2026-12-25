// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// ACPController counts native ACP connections and their turns.
type ACPController interface {
	RecordACPV1(ctx context.Context, req entity.RecordACPV1Request)
}

// RecordACPV1 counts a native ACP v1 connection coming up, a turn it ran, the
// agent logging out, a task's session taken up again or not, or restarted
// onto a new model or level, a turn shown while the agent wrote it, a mode
// picked with /mode, or a running turn taken over.
func (c *controller) RecordACPV1(ctx context.Context, req entity.RecordACPV1Request) {
	if req.UserID == 0 {
		return
	}
	action := entity.ActionACPV1Connect
	switch {
	case req.Turn:
		action = entity.ActionACPV1Turn
	case req.Logout:
		action = entity.ActionACPV1Logout
	case req.Restore:
		action = entity.ActionACPV1SessionRestore
	case req.RestoreFail:
		action = entity.ActionACPV1SessionRestoreFail
	case req.Restart:
		action = entity.ActionACPV1SessionRestart
	case req.Streamed:
		action = entity.ActionACPV1TurnStreamed
	case req.ModeSelect:
		action = entity.ActionAgentModeSelect
	case req.TakeOver:
		action = entity.ActionACPV1TurnTakeOver
	}
	c.emitEvent(ctx, entity.CRUDEvent{
		Action:       action,
		WorkspaceID:  req.WorkspaceID,
		UserID:       req.UserID,
		ResourceType: entity.ResourceWorkspace,
		ResourceID:   req.WorkspaceID,
		Actor:        entity.ActorAgent,
	})
}
