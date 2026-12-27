// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package livestream

import (
	"context"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// RequestRefuser is the MCP manager, as RefuseClosedTaskRequests uses it.
type RequestRefuser interface {
	HoldsCard(cardID int64) bool
	RefuseCardRequest(ctx context.Context, cardID int64, metadata []byte)
	RefuseTaskRequests(ctx context.Context, taskID int64)
}

// RefuseClosedTaskRequests tells an agent no when what it waits to be allowed
// belongs to a task that was completed, rejected or deleted, from wherever.
func RefuseClosedTaskRequests(ctx context.Context, repo base.Repository, servers RequestRefuser, ev entity.CRUDEvent) {
	switch {
	case ev.Action == entity.ActionTaskDelete:
		servers.RefuseTaskRequests(ctx, ev.ResourceID)
	case ev.Action == entity.ActionMessageUpdate && servers.HoldsCard(ev.ResourceID):
		if m, err := repo.SystemGetMessage(ctx, ev.ResourceID); err == nil {
			servers.RefuseCardRequest(ctx, ev.ResourceID, m.Metadata)
		}
	}
}
