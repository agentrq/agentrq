// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package telemetryaggregator

import (
	"context"
	"time"

	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/data/writepass"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	"github.com/agentrq/agentrq/backend/internal/service/rollup"
)

const (
	aggregationTypeHourly  = "hourly"
	aggregationTypeDaily   = "daily"
	aggregationTypeMonthly = "monthly"

	hourKeyFormat = "2006-01-02T15"
	dayKeyFormat  = "2006-01-02"
)

type Service interface {
	// Start rolls up until ctx ends, and answers a channel closed once it
	// has: a roll-up under way then is finished first, since its period is
	// claimed and nobody would do it again.
	Start(ctx context.Context) <-chan struct{}
}

type aggregator struct {
	repo base.Repository
	// A test sets these: how often the clock is looked at, and the clock.
	every time.Duration
	now   func() time.Time
	// looked is the last tick, by which one after a pause makes up for what
	// it missed.
	looked time.Time
}

// New builds the telemetry aggregator. It rolls the raw telemetries table up
// into hourly_telemetries at the top of every hour, hourly_telemetries into
// daily_telemetries once a day, and daily_telemetries into
// monthly_telemetries once a day for as long as the month stays open — see
// tick for exactly when each one fires.
func New(repo base.Repository) Service {
	return &aggregator{repo: repo, every: time.Minute, now: time.Now}
}

func (a *aggregator) Start(ctx context.Context) <-chan struct{} {
	ticker := time.NewTicker(a.every)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer ticker.Stop()
		zlog.Info().Msg("telemetryaggregator: background poller started (interval: 1m)")
		for {
			select {
			case <-ctx.Done():
				zlog.Info().Msg("telemetryaggregator: background poller stopped")
				return
			case <-ticker.C:
				// Both may have been ready: a stopped one starts no new run.
				if ctx.Err() == nil {
					a.round(ctx)
				}
			}
		}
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
	defer recovery.Log("telemetryaggregator: catching up")
	missed := func(claimType, layout string, step time.Duration, now time.Time) []time.Time {
		key, _, err := a.repo.LatestTelemetryAggregation(ctx, claimType)
		if err != nil {
			zlog.Error().Err(err).Msg("telemetryaggregator: failed to look for missed periods")
		}
		return rollup.Missed(key, layout, step, now)
	}
	const day = 24 * time.Hour
	for _, hour := range missed(aggregationTypeHourly, hourKeyFormat, time.Hour, now) {
		a.runHourly(ctx, hour.Add(time.Hour))
	}
	for _, d := range missed(aggregationTypeDaily, dayKeyFormat, day, now.Add(-15*time.Minute)) {
		a.runDaily(ctx, d.Add(day))
	}
	// Claimed under the day it ran, the one after the last it sums.
	for _, d := range missed(aggregationTypeMonthly, dayKeyFormat, day, now.Add(day-30*time.Minute)) {
		a.runMonthly(ctx, d)
	}
}

// tick checks the current UTC minute against the three fixed run times.
// Ticks are 1 minute apart and the checks are exact-match: a run whose minute
// passes in a slow previous run is made by catchUp.
func (a *aggregator) tick(ctx context.Context, now time.Time) {
	now = now.Truncate(time.Minute)

	if now.Minute() == 0 {
		a.runHourly(ctx, now)
	}
	if now.Hour() == 0 && now.Minute() == 15 {
		a.runDaily(ctx, now)
	}
	if now.Hour() == 0 && now.Minute() == 30 {
		a.runMonthly(ctx, now)
	}
}

// runHourly aggregates the hour that just ended: [now-1h, now).
func (a *aggregator) runHourly(ctx context.Context, now time.Time) {
	defer recovery.Log("telemetryaggregator: runHourly")
	periodStart := now.Add(-time.Hour)
	periodEnd := now

	claimed, err := a.repo.ClaimTelemetryAggregation(ctx, aggregationTypeHourly, periodStart.Format(hourKeyFormat))
	if err != nil {
		zlog.Error().Err(err).Msg("telemetryaggregator: failed to claim hourly aggregation")
		return
	}
	if !claimed {
		return
	}

	if err := a.repo.AggregateHourlyTelemetry(ctx, periodStart.Unix(), periodEnd.Unix()); err != nil {
		zlog.Error().Err(err).Time("period_start", periodStart).Msg("telemetryaggregator: hourly aggregation failed")
		return
	}
	zlog.Info().Time("period_start", periodStart).Msg("telemetryaggregator: hourly aggregation complete")
}

// runDaily aggregates the day that just ended: [today's midnight - 24h, today's midnight).
func (a *aggregator) runDaily(ctx context.Context, now time.Time) {
	defer recovery.Log("telemetryaggregator: runDaily")
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	periodStart := todayStart.AddDate(0, 0, -1)
	periodEnd := todayStart

	claimed, err := a.repo.ClaimTelemetryAggregation(ctx, aggregationTypeDaily, periodStart.Format(dayKeyFormat))
	if err != nil {
		zlog.Error().Err(err).Msg("telemetryaggregator: failed to claim daily aggregation")
		return
	}
	if !claimed {
		return
	}

	if err := a.repo.AggregateDailyTelemetry(ctx, periodStart.Unix(), periodEnd.Unix()); err != nil {
		zlog.Error().Err(err).Time("period_start", periodStart).Msg("telemetryaggregator: daily aggregation failed")
		return
	}
	zlog.Info().Time("period_start", periodStart).Msg("telemetryaggregator: daily aggregation complete")
}

// runMonthly re-aggregates the month yesterday was in from
// daily_telemetries: [that month's start, today's midnight). It runs every day
// rather than once at month end, so the row for the month is always current
// through yesterday — and the run on the 1st closes the previous month with
// its last day, where taking today's month would sum nothing. The claim key is
// the day it ran, not the month, so this daily re-run is never blocked by its
// own earlier claims.
func (a *aggregator) runMonthly(ctx context.Context, now time.Time) {
	defer recovery.Log("telemetryaggregator: runMonthly")
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	yesterday := todayStart.AddDate(0, 0, -1)
	periodStart := time.Date(yesterday.Year(), yesterday.Month(), 1, 0, 0, 0, 0, time.UTC)
	periodEnd := todayStart

	claimed, err := a.repo.ClaimTelemetryAggregation(ctx, aggregationTypeMonthly, now.Format(dayKeyFormat))
	if err != nil {
		zlog.Error().Err(err).Msg("telemetryaggregator: failed to claim monthly aggregation")
		return
	}
	if !claimed {
		return
	}

	if err := a.repo.AggregateMonthlyTelemetry(ctx, periodStart.Unix(), periodEnd.Unix()); err != nil {
		zlog.Error().Err(err).Time("period_start", periodStart).Msg("telemetryaggregator: monthly aggregation failed")
		return
	}
	zlog.Info().Time("period_start", periodStart).Msg("telemetryaggregator: monthly aggregation complete")
}
