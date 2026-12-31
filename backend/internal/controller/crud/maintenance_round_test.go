// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/data/writepass/writepasstest"
)

// A server that stops in maintenance begins no more of this work.
func TestNoRoundAsTheServerStopsInMaintenance(t *testing.T) {
	writepasstest.NoRound(t, func(ctx context.Context) { (&controller{}).runGitSync(ctx) })
	writepasstest.NoRound(t, func(ctx context.Context) { (&controller{}).runAccountDeletions(ctx) })
	writepasstest.NoRound(t, func(ctx context.Context) {
		told := make(chan struct{}, 1)
		told <- struct{}{}
		(&controller{filesNotify: told}).runFileRemovals(ctx)
	})
}
