// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"

	zlog "github.com/rs/zerolog/log"
)

// memorySweeper is the part of the crud controller the sweep runs.
type memorySweeper interface {
	DeleteOrphanedMemories(ctx context.Context) (int, error)
}

// sweepOrphanedMemories deletes the memories of workspaces deleted before
// their memories went with them. It runs at every start, not once: during a
// rolling update a server of an earlier version still leaves some behind.
func sweepOrphanedMemories(ctx context.Context, m memorySweeper) {
	n, err := m.DeleteOrphanedMemories(ctx)
	if err != nil {
		zlog.Error().Err(err).Int("deleted", n).Msg("memories: deleting those of deleted workspaces failed; the next start tries again")
		return
	}
	if n > 0 {
		zlog.Info().Int("deleted", n).Msg("memories: deleted those of deleted workspaces")
	}
}
