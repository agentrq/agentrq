// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	mathrand "math/rand/v2"
	"time"

	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/data/writepass"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
)

// machineSweepInterval is how often the agents of machines away too long are
// marked away, and away and finished sessions past keeping are removed. A session outlives
// the threshold by at most this much.
const machineSweepInterval = 5 * time.Minute

// sweepJitter is the most each wait between sweeps is lengthened by, a random
// whole number of seconds, so instances started together do not sweep
// together.
const sweepJitter = 2 * time.Minute

// machineSweeper is the part of the crud controller the sweep runs.
type machineSweeper interface {
	MarkStaleSessionsAway(ctx context.Context) (int64, error)
	DeleteExpiredAwaySessions(ctx context.Context) (int64, error)
	DeleteFinishedSessions(ctx context.Context) (int64, error)
}

// startMachineSweep marks the sessions of stale machines away every interval,
// plus up to jitter, until ctx ends. Every backend instance runs it; each step
// is idempotent.
func startMachineSweep(ctx context.Context, m machineSweeper, every, jitter time.Duration) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		timer := time.NewTimer(sweepWait(every, jitter))
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				sweepMachines(ctx, m)
				timer.Reset(sweepWait(every, jitter))
			}
		}
	}()
	return done
}

// sweepWait is every plus a random whole number of seconds up to jitter.
func sweepWait(every, jitter time.Duration) time.Duration {
	return every + time.Duration(mathrand.N(int64(jitter/time.Second)+1))*time.Second
}

func sweepMachines(ctx context.Context, m machineSweeper) {
	defer recovery.Log("sweeping machine sessions")
	end, ok := writepass.Begin(ctx)
	if !ok {
		return
	}
	defer end()
	marked, err := m.MarkStaleSessionsAway(ctx)
	if err != nil {
		zlog.Error().Err(err).Msg("machines: marking the sessions of stale machines away failed; retried at the next sweep")
		marked = 0
	} else if marked > 0 {
		zlog.Info().Int64("marked", marked).Msg("machines: marked the sessions of stale machines away")
	}
	expired, err := m.DeleteExpiredAwaySessions(ctx)
	if err != nil {
		zlog.Error().Err(err).Msg("machines: removing expired away sessions failed; retried at the next sweep")
		expired = 0
	} else if expired > 0 {
		zlog.Info().Int64("deleted", expired).Msg("machines: removed expired away sessions")
	}
	finished, err := m.DeleteFinishedSessions(ctx)
	if err != nil {
		zlog.Error().Err(err).Msg("machines: removing finished sessions failed; retried at the next sweep")
		finished = 0
	} else if finished > 0 {
		zlog.Info().Int64("deleted", finished).Msg("machines: removed finished sessions")
	}
	// One line for the sweep, never one a session: a failed step counts none.
	if marked > 0 || expired > 0 || finished > 0 {
		audit.SuccessFromContext(ctx, audit.MachineTerminalSweep).Int64("marked_away", marked).
			Int64("expired_deleted", expired).Int64("finished_deleted", finished).
			Msg("terminals swept")
	}
}
