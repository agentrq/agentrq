// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/data/writepass/writepasstest"
)

// A server that stops in maintenance begins no more of this work.
func TestNoRoundAsTheServerStopsInMaintenance(t *testing.T) {
	writepasstest.NoRound(t, func(ctx context.Context) { sweepMachines(ctx, nil) })
	writepasstest.NoRound(t, func(ctx context.Context) { sweepPano(ctx, nil) })
	writepasstest.NoRound(t, func(ctx context.Context) { sweepForks(ctx, nil) })
}
