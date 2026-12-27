// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// closedTaskRefuser is the MCP manager, as refuseWhenTaskClosed uses it.
type closedTaskRefuser interface {
	HoldsCard(cardID int64) bool
	RefuseCardRequest(ctx context.Context, cardID int64, metadata []byte)
	RefuseTaskRequests(ctx context.Context, taskID int64)
}

type cardReader interface {
	SystemGetMessage(ctx context.Context, id int64) (model.Message, error)
}

// refuseWhenTaskClosed tells an agent no when what it waits to be allowed
// belongs to a task that was completed, rejected or deleted, from wherever.
func refuseWhenTaskClosed(ctx context.Context, cards cardReader, servers closedTaskRefuser, event entity.CRUDEvent) {
	switch {
	case event.Action == entity.ActionTaskDelete:
		servers.RefuseTaskRequests(ctx, event.ResourceID)
	case event.Action == entity.ActionMessageUpdate && servers.HoldsCard(event.ResourceID):
		if m, err := cards.SystemGetMessage(ctx, event.ResourceID); err == nil {
			servers.RefuseCardRequest(ctx, event.ResourceID, m.Metadata)
		}
	}
}
