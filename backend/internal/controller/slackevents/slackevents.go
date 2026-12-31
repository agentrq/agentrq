// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package slackevents runs each Slack event at most once. Slack redelivers
// an event it got no answer for within three seconds, with the same event
// id, up to three times over about five minutes; an event is run only by
// the delivery that claims its id first, in the database every instance
// shares.
package slackevents

import (
	"context"
	"fmt"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/data/writepass"
	repo "github.com/agentrq/agentrq/backend/internal/repository/slackevents"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	zlog "github.com/rs/zerolog/log"
)

// ErrClaim is a claim that could not be written.
const ErrClaim err = "slack: claim an event"

// The defaults: Slack's last retry comes about five minutes after the event,
// so a claim is kept an hour, a wide margin, and swept every ten minutes.
const (
	DefaultKeep       = time.Hour
	DefaultSweepEvery = 10 * time.Minute
)

// Controller claims Slack events and sweeps the old claims.
type Controller interface {
	// Claim reports whether delivery is its event's first: the one to run
	// it. An event with no id is always run.
	Claim(ctx context.Context, delivery entity.SlackEventDelivery) (bool, error)
	// Start sweeps the claims older than Keep, every SweepEvery, until ctx
	// is done.
	Start(ctx context.Context) <-chan struct{}
}

// Params are the controller's dependencies.
type Params struct {
	Repository repo.Repository
	// Keep and SweepEvery are DefaultKeep and DefaultSweepEvery when zero.
	Keep       time.Duration
	SweepEvery time.Duration
	// Now is time.Now when nil.
	Now func() time.Time
}

type controller struct {
	repo       repo.Repository
	keep       time.Duration
	sweepEvery time.Duration
	now        func() time.Time
}

// New returns the controller.
func New(p Params) Controller {
	c := &controller{repo: p.Repository, keep: p.Keep, sweepEvery: p.SweepEvery, now: p.Now}
	if c.keep == 0 {
		c.keep = DefaultKeep
	}
	if c.sweepEvery == 0 {
		c.sweepEvery = DefaultSweepEvery
	}
	if c.now == nil {
		c.now = time.Now
	}
	return c
}

func (c *controller) Claim(ctx context.Context, delivery entity.SlackEventDelivery) (bool, error) {
	if delivery.EventID == "" {
		return true, nil
	}
	first, err := c.repo.Claim(ctx, model.SlackEventClaim{EventID: delivery.EventID, ClaimedAt: c.now()})
	if err != nil {
		return false, fmt.Errorf("%w %s: %w", ErrClaim, delivery.EventID, err)
	}
	if !first {
		zlog.Debug().Str("eventID", delivery.EventID).Int("retryNum", delivery.RetryNum).
			Str("retryReason", delivery.RetryReason).Msg("[slack/events] duplicate delivery, not run")
	}
	return first, nil
}

func (c *controller) Start(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(c.sweepEvery)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				c.sweep(ctx)
			}
		}
	}()
	return done
}

// sweep deletes the claims older than keep. A failure is only logged: the
// next sweep deletes them.
func (c *controller) sweep(ctx context.Context) {
	defer recovery.Log("[slack/events] sweeping old event claims")
	end, ok := writepass.Begin(ctx)
	if !ok {
		return
	}
	defer end()
	n, err := c.repo.Sweep(ctx, c.now().Add(-c.keep))
	if err != nil {
		zlog.Warn().Err(err).Msg("[slack/events] sweeping old event claims failed")
		return
	}
	zlog.Debug().Int64("swept", n).Msg("[slack/events] swept old event claims")
}
