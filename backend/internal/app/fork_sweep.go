// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/writepass"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
)

const (
	// forkSweepInterval is how often the forks left without their task are
	// taken back. Not only at the start: their machine connects after it.
	forkSweepInterval = time.Minute
	forkSweepJitter   = 15 * time.Second
)

// forkSweeper is autofork.Forker.
type forkSweeper interface {
	TakeBackLeft(ctx context.Context)
}

// startForkSweep has f take back what is left every interval, plus up to
// jitter, until ctx ends.
func startForkSweep(ctx context.Context, f forkSweeper, every, jitter time.Duration) <-chan struct{} {
	return ending(func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(sweepWait(every, jitter)):
				sweepForks(ctx, f)
			}
		}
	})
}

func sweepForks(ctx context.Context, f forkSweeper) {
	defer recovery.Log("taking back forks left without their task")
	end, ok := writepass.Begin(ctx)
	if !ok {
		return
	}
	defer end()
	f.TakeBackLeft(ctx)
}
