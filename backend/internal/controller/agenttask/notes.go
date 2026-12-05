// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agenttask

import (
	"context"

	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// RecordAgentNote records the note a task of the workspace's owner was
// handed with, unless the task already names it or has never been handed
// any. A failure is logged: the task goes to the agent all the same. The
// owner is the one read when the server started.
func (c Controller) RecordAgentNote(ctx context.Context, taskID, recorded int64, note string) {
	userID := c.started.UserID
	if (recorded == 0 && note == "") || model.AgentNoteID(userID, note) == recorded {
		return
	}
	if err := c.Repo.RecordAgentNote(ctx, userID, taskID, note); err != nil {
		zlog.Warn().Err(err).Int64("taskID", taskID).Msg("could not record the note a task was handed with")
	}
}
