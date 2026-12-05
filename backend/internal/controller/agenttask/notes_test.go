// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agenttask

import (
	"context"
	"errors"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// A hand-off is recorded when it sends a note other than the one the task
// names; nothing is written for the same note again, or for a task never
// handed one that is handed none. A failed write is only logged.
func TestRecordAgentNote(t *testing.T) {
	ctx := context.Background()
	const user = int64(9)
	for _, tc := range []struct {
		name     string
		recorded int64
		note     string
		writes   bool
		err      error
	}{
		{"first hand-off", 0, "Keep me posted.", true, nil},
		{"note edited", model.AgentNoteID(user, "Old."), "Keep me posted.", true, nil},
		{"note emptied", model.AgentNoteID(user, "Old."), "", true, nil},
		{"same note again", model.AgentNoteID(user, "Keep me posted."), "Keep me posted.", false, nil},
		{"never any note", 0, "", false, nil},
		{"write fails", 0, "Keep me posted.", true, errors.New("database unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The owner is the workspace's as read when the server started.
			e := newEnv(t, model.Workspace{ID: memParent, UserID: user})
			if tc.writes {
				e.repo.EXPECT().RecordAgentNote(ctx, user, int64(42), tc.note).Return(tc.err)
			}
			e.c.RecordAgentNote(ctx, 42, tc.recorded, tc.note)
		})
	}
}
