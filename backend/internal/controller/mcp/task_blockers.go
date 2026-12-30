// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"

	zlog "github.com/rs/zerolog/log"
)

// SetOpenBlockers gives the server what says whether a task waits on another that is
// not completed. Called before the server is handed out, never after.
func (ps *WorkspaceServer) SetOpenBlockers(fn func(ctx context.Context, taskID int64) (bool, error)) {
	ps.hasOpenBlockers = fn
}

// waitsOnTask reports whether a not started task waits on another. One that cannot
// be read is held too: the poller asks again.
func (ps *WorkspaceServer) waitsOnTask(ctx context.Context, taskID int64) bool {
	if ps.hasOpenBlockers == nil {
		return false
	}
	waits, err := ps.hasOpenBlockers(ctx, taskID)
	if err != nil {
		zlog.Warn().Err(err).Int64("task_id", taskID).Msg("could not read whether a task waits on another")
	}
	return waits || err != nil
}
