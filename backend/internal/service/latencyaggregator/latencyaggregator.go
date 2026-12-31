// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package latencyaggregator

import (
	"context"
	"sync"
	"time"

	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/data/writepass"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	"github.com/agentrq/agentrq/backend/internal/service/rollup"
	"github.com/agentrq/agentrq/backend/internal/service/tasklatency"
)

type Service interface {
	// Start rolls up until ctx ends, and answers a channel closed once it
	// has: work under way then is finished first, since it is claimed and
	// nobody would do it again.
	Start(ctx context.Context) <-chan struct{}
}

type aggregator struct {
	repo  base.Repository
	every time.Duration
	now   func() time.Time
	// looked is the last tick, by which one after a pause makes up for what
	// it missed.
	looked time.Time
}

// New builds the task latency aggregator. On the telemetry aggregator's
// schedule, it rolls task_latencies up into hourly_task_latencies at the top
// of every hour, hourly into daily at 00:15 UTC, and daily into monthly at
// 00:30 UTC. Each run is claimed first, so several backend instances never
// roll the same period up twice.
func New(repo base.Repository) Service {
	return &aggregator{repo: repo, every: time.Minute, now: time.Now}
}

func (a *aggregator) Start(ctx context.Context) <-chan struct{} {
	work := context.WithoutCancel(ctx)
	var running sync.WaitGroup
	running.Go(func() {
		a.backfill(work)
		a.moveForkStatistics(ctx) // after it, as it writes under the workspace a task is in
	})
	ticker := time.NewTicker(a.every)
	running.Go(func() {
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				// Both may have been ready: a stopped one starts no new run.
				if ctx.Err() == nil {
					a.round(ctx)
				}
			}
		}
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		running.Wait()
	}()
	return done
}

// round is a tick, held while maintenance lasts. The first of a server, and
// one after a pause, first makes up for the periods nobody rolled up.
func (a *aggregator) round(ctx context.Context) {
	end, ok := writepass.Begin(ctx)
	if !ok {
		return
	}
	defer end()
	ctx, now := context.WithoutCancel(ctx), a.now().UTC()
	if now.Sub(a.looked) > 2*a.every {
		a.catchUp(ctx, now)
	}
	a.looked = now
	a.tick(ctx, now)
}

// catchUp runs what was missed, in the order it was due: the days are rolled
// up from the hours, and the months from the days.
func (a *aggregator) catchUp(ctx context.Context, now time.Time) {
	defer recovery.Log("latencyaggregator: catching up")
	missed := func(claimType, layout string, step time.Duration, now time.Time) []time.Time {
		key, _, err := a.repo.LatestTelemetryAggregation(ctx, claimType)
		if err != nil {
			zlog.Error().Err(err).Msg("latencyaggregator: failed to look for missed periods")
		}
		return rollup.Missed(key, layout, step, now)
	}
	const day = 24 * time.Hour
	for _, hour := range missed(tasklatency.ClaimHourly, tasklatency.HourKeyFormat, time.Hour, now) {
		a.tick(ctx, hour.Add(time.Hour))
	}
	for _, d := range missed(tasklatency.ClaimDaily, tasklatency.DayKeyFormat, day, now.Add(-15*time.Minute)) {
		a.tick(ctx, d.Add(day+15*time.Minute))
	}
	// Claimed under the day it ran, the one after the last it sums.
	for _, d := range missed(tasklatency.ClaimMonthly, tasklatency.DayKeyFormat, day, now.Add(day-30*time.Minute)) {
		a.tick(ctx, d.Add(30*time.Minute))
	}
}

// tick matches the minute exactly, like the telemetry aggregator: a run whose
// minute passes is made by catchUp.
func (a *aggregator) tick(ctx context.Context, now time.Time) {
	now = now.Truncate(time.Minute)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)

	if now.Minute() == 0 {
		start := now.Add(-time.Hour)
		a.run(ctx, tasklatency.ClaimHourly, start.Format(tasklatency.HourKeyFormat), start, now, a.repo.AggregateHourlyTaskLatency)
	}
	if now.Hour() == 0 && now.Minute() == 15 {
		start := today.AddDate(0, 0, -1)
		a.run(ctx, tasklatency.ClaimDaily, start.Format(tasklatency.DayKeyFormat), start, today, a.repo.AggregateDailyTaskLatency)
	}
	if now.Hour() == 0 && now.Minute() == 30 {
		// The month yesterday was in, so the run on the 1st closes the
		// previous month with its last day rather than summing nothing.
		yesterday := today.AddDate(0, 0, -1)
		start := time.Date(yesterday.Year(), yesterday.Month(), 1, 0, 0, 0, 0, time.UTC)
		a.run(ctx, tasklatency.ClaimMonthly, today.Format(tasklatency.DayKeyFormat), start, today, a.repo.AggregateMonthlyTaskLatency)
	}
}

func (a *aggregator) run(ctx context.Context, claimType, key string, start, end time.Time, aggregate func(context.Context, int64, int64) error) {
	defer recovery.Log("latencyaggregator: run")
	claimed, err := a.repo.ClaimTelemetryAggregation(ctx, claimType, key)
	if err != nil {
		zlog.Error().Err(err).Str("type", claimType).Msg("latencyaggregator: failed to claim")
		return
	}
	if !claimed {
		return
	}
	if err := aggregate(ctx, start.Unix(), end.Unix()); err != nil {
		zlog.Error().Err(err).Str("type", claimType).Time("period_start", start).Msg("latencyaggregator: aggregation failed")
	}
}

// moveForkStatistics gives the parents what their forks still count on their
// own. It runs at every start and under no claim: it finds nothing once moved,
// and an older server still running during an update may have counted more.
func (a *aggregator) moveForkStatistics(ctx context.Context) {
	defer recovery.Log("latencyaggregator: moveForkStatistics")
	end, ok := writepass.Begin(ctx)
	if !ok {
		return
	}
	defer end()
	moved, err := a.repo.MoveForkStatistics(context.WithoutCancel(ctx))
	if err != nil {
		zlog.Error().Err(err).Int("forks", moved).Msg("latencyaggregator: failed to move the forks' statistics to their parents; the next start tries again")
		return
	}
	if moved > 0 {
		zlog.Info().Int("forks", moved).Msg("latencyaggregator: moved the forks' statistics to their parents")
	}
}

// backfill runs once per deployment, in the background: the first instance to
// claim it builds the latency of every task closed before it was recorded and
// the rollups over every complete period, then claims those periods so the
// stats read them. The claim is kept even if the run fails, so a failure is
// never retried at every boot; the SQL in backend/sql/backfill is the fallback.
func (a *aggregator) backfill(ctx context.Context) {
	defer recovery.Log("latencyaggregator: backfill")
	claimed, err := a.repo.ClaimTelemetryAggregation(ctx, tasklatency.ClaimBackfill, tasklatency.BackfillKey)
	if err != nil {
		zlog.Error().Err(err).Msg("latencyaggregator: failed to claim the backfill")
		return
	}
	if !claimed {
		return
	}
	now := a.now().UTC()
	hourCut := now.Truncate(time.Hour)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	added, err := a.repo.BackfillTaskLatency(ctx, hourCut.Unix(), today.Unix())
	if err != nil {
		zlog.Error().Err(err).Int("tasks", added).Msg("latencyaggregator: backfill failed; run backend/sql/backfill by hand")
		return
	}
	for _, c := range []struct{ typ, key string }{
		{tasklatency.ClaimHourly, hourCut.Add(-time.Hour).Format(tasklatency.HourKeyFormat)},
		{tasklatency.ClaimDaily, today.AddDate(0, 0, -1).Format(tasklatency.DayKeyFormat)},
		{tasklatency.ClaimMonthly, today.Format(tasklatency.DayKeyFormat)},
	} {
		// Already claimed means the aggregator got there first, which is fine.
		if _, err := a.repo.ClaimTelemetryAggregation(ctx, c.typ, c.key); err != nil {
			zlog.Error().Err(err).Str("type", c.typ).Msg("latencyaggregator: failed to claim a backfilled period")
		}
	}
	zlog.Info().Int("tasks", added).Msg("latencyaggregator: backfill complete")
}
