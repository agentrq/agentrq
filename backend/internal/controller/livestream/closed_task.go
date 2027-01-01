// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package livestream

import (
	"context"
	"errors"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	zlog "github.com/rs/zerolog/log"
)

// A closed card has no buttons left: while it cannot be read its agent waits,
// and nobody can answer it by hand.
const (
	readTries = 3
	readAgain = time.Second
)

// RequestRefuser is the MCP manager, as RefuseClosedTaskRequests uses it.
type RequestRefuser interface {
	HoldsCard(cardID int64) bool
	RefuseCardRequest(ctx context.Context, cardID int64, metadata []byte)
	RefuseTaskRequests(ctx context.Context, taskID int64)
	Delete(workspaceID int64)
}

// RefuseClosedTaskRequests tells an agent no when what it waits to be allowed
// belongs to a task that was completed, rejected or deleted, alone or with its
// workspace, from wherever.
func RefuseClosedTaskRequests(ctx context.Context, repo base.Repository, servers RequestRefuser, ev entity.CRUDEvent) {
	switch {
	case ev.Action == entity.ActionTaskDelete:
		servers.RefuseTaskRequests(ctx, ev.ResourceID)
	// Moved, its agents work for the account it left.
	case ev.Action == entity.ActionWorkspaceDelete, ev.Action == entity.ActionWorkspaceMove:
		servers.Delete(ev.WorkspaceID)
	case ev.Action == entity.ActionMessageUpdate && servers.HoldsCard(ev.ResourceID):
		refuseCard(ctx, repo, servers, ev.ResourceID)
	}
}

func refuseCard(ctx context.Context, repo base.Repository, servers RequestRefuser, cardID int64) {
	for try := 1; ; try++ {
		m, err := repo.SystemGetMessage(ctx, cardID)
		if err == nil {
			servers.RefuseCardRequest(ctx, cardID, m.Metadata)
			return
		}
		if errors.Is(err, base.ErrNotFound) {
			return // deleted with its task, which refuses them all
		}
		if try == readTries {
			zlog.Error().Err(err).Int64("message_id", cardID).Msg("could not read a permission card that changed: its agent may wait on a closed task")
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(readAgain):
		}
	}
}
