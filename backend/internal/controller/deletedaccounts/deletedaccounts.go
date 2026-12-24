// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package deletedaccounts is what happens after an account is deleted: its
// tokens stop working at once, what a request under way wrote behind the
// deletion is deleted too, and the row it left is purged once the admin's
// retention is over.
package deletedaccounts

import (
	"context"
	"fmt"
	"maps"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mustafaturan/monoflake"
	"github.com/robfig/cron/v3"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/cleanup"
	svclog "github.com/agentrq/agentrq/backend/internal/service/log"
)

const (
	// DefaultRetention is how long a deleted account's row is kept when the
	// config does not say.
	DefaultRetention = "1y"
	// MinRetention is the least it may be kept: the row is what refuses the
	// account's tokens, and a launch token lasts this long.
	MinRetention = auth.SupervisorLaunchTokenTTL

	// refreshEvery is how soon an instance hears of an account deleted on
	// another one.
	refreshEvery = 30 * time.Second
	// tokenWindow is how long a deleted account is remembered: the longest
	// its tokens last, and an hour for clocks that disagree. A workspace's
	// token lasts longer, and stops with its workspace.
	tokenWindow = auth.SupervisorLaunchTokenTTL + time.Hour
	// clearWindow is how long after its deletion an account is cleared again
	// at each run, for what was written behind it. One never cleared is
	// tried whatever its age.
	clearWindow = 7 * 24 * time.Hour
	// daily is when Run runs, in UTC.
	daily = "30 0 * * *"
	// startDelay is when it first runs after a start: a server that is off
	// at that time every night has no other.
	startDelay = 5 * time.Minute
)

// ErrRetention refuses a retention the server cannot honor.
const ErrRetention err = "account.deletedRetention"

// ParseRetention reads account.deletedRetention: days as 90d, or years as
// 1y. Empty is DefaultRetention.
func ParseRetention(s string) (time.Duration, error) {
	if s == "" {
		s = DefaultRetention
	}
	d, err := cleanup.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("%w: %w", ErrRetention, err)
	}
	if d < MinRetention {
		return 0, fmt.Errorf("%w: %q is under %d days, the longest a deleted account's tokens last", ErrRetention, s, int(MinRetention/(24*time.Hour)))
	}
	return d, nil
}

// Repository is what the controller reads and purges.
type Repository interface {
	ListAccountsDeletedSince(ctx context.Context, since time.Time) ([]int64, error)
	ListAccountsToClear(ctx context.Context, since time.Time) ([]int64, error)
	ListAccountsDeletedBefore(ctx context.Context, before time.Time) ([]int64, error)
	PurgeDeletedAccount(ctx context.Context, userID int64, before time.Time) (bool, error)
}

// Work is what the controller has done elsewhere.
type Work struct {
	// Clear deletes what a deleted account still has: what was written
	// after its deletion, or all of it when that never finished.
	Clear func(ctx context.Context, userID int64) error
	// RemoveFiles removes the files deleted accounts left in storage.
	RemoveFiles func(ctx context.Context) error
	// Close closes the connections this instance holds for an account, each
	// of which checked its token only when it opened.
	Close func(userID int64)
}

// Controller follows an account after its deletion.
type Controller interface {
	// Has reports whether the account, by its base62 id, was deleted. It
	// reads no database: every request with a token asks.
	Has(userID string) bool
	// Add remembers an account this instance just deleted, and closes what
	// it holds open.
	Add(userID int64)
	// Load reads the accounts deleted lately, before the first request.
	Load(ctx context.Context) error
	// Start keeps them current, closing what is open for each one it hears
	// of, and calls Run soon and then once a day, until ctx is done.
	Start(ctx context.Context, w Work)
	// Run is the daily job: it clears the accounts whose data is still
	// there, and again those deleted lately,
	// purges the rows older than the retention, each cleared first, and
	// removes the files left.
	Run(ctx context.Context, w Work)
}

// Params are the controller's dependencies.
type Params struct {
	Repository Repository
	// Retention is how long a deleted account's row is kept.
	Retention time.Duration
	// RefreshEvery and Daily, a cron schedule, are the defaults when zero.
	RefreshEvery time.Duration
	Daily        string
	// Now is time.Now when nil.
	Now func() time.Time
}

type controller struct {
	repo         Repository
	retention    time.Duration
	refreshEvery time.Duration
	daily        string
	now          func() time.Time

	// ids is never changed once published: Add and a load each publish a new
	// one, under mu, so Has is one atomic read.
	mu  sync.Mutex
	ids atomic.Pointer[map[string]struct{}]
	// close is Work.Close once started, under mu too.
	close func(userID int64)
}

// New returns the controller.
func New(p Params) Controller {
	c := &controller{repo: p.Repository, retention: p.Retention, refreshEvery: p.RefreshEvery, daily: p.Daily, now: p.Now}
	if c.refreshEvery == 0 {
		c.refreshEvery = refreshEvery
	}
	if c.daily == "" {
		c.daily = daily
	}
	if c.now == nil {
		c.now = time.Now
	}
	c.ids.Store(&map[string]struct{}{})
	return c
}

func key(userID int64) string { return monoflake.ID(userID).String() }

func (c *controller) Has(userID string) bool {
	_, ok := (*c.ids.Load())[userID]
	return ok
}

func (c *controller) Add(userID int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.publish([]int64{userID})
}

// publish adds userIDs to the accounts known. None is ever taken out: a
// deleted account never comes back, and a load that began before an Add must
// not lose it.
func (c *controller) publish(userIDs []int64) {
	next := maps.Clone(*c.ids.Load())
	var heard []int64
	for _, id := range userIDs {
		if _, known := next[key(id)]; !known {
			next[key(id)] = struct{}{}
			heard = append(heard, id)
		}
	}
	c.ids.Store(&next)
	// Only now, so what is closed cannot open again; and not waited for, as
	// an agent's connection may take seconds to end.
	if c.close != nil && len(heard) > 0 {
		go func(close func(int64)) {
			for _, id := range heard {
				close(id)
			}
		}(c.close)
	}
}

func (c *controller) Load(ctx context.Context) error {
	ids, err := c.repo.ListAccountsDeletedSince(ctx, c.now().UTC().Add(-tokenWindow))
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.publish(ids)
	return nil
}

func (c *controller) Start(ctx context.Context, w Work) {
	c.mu.Lock()
	c.close = w.Close
	c.mu.Unlock()
	go func() {
		tick, first := time.NewTicker(c.refreshEvery), time.NewTimer(startDelay)
		defer tick.Stop()
		defer first.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-first.C:
				go c.Run(ctx, w)
			case <-tick.C:
				// Those known stay known: only a newer deletion elsewhere is
				// missed until the next one.
				if err := c.Load(ctx); err != nil {
					zlog.Warn().Err(err).Msg("accounts: could not read the deleted accounts; retried shortly")
				}
			}
		}
	}()

	jobs := cron.New(cron.WithLogger(svclog.Cron{}), cron.WithLocation(time.UTC))
	if _, err := jobs.AddFunc(c.daily, func() { c.Run(ctx, w) }); err != nil {
		zlog.Error().Err(err).Msg("accounts: could not schedule the daily purge of deleted accounts")
		return
	}
	jobs.Start()
	go func() {
		<-ctx.Done()
		jobs.Stop()
	}()
}

// Run may run on every instance, and any number of times: clearing an account
// twice finds nothing the second time, and a row is purged by one of them.
func (c *controller) Run(ctx context.Context, w Work) {
	now := c.now().UTC()
	toClear, err := c.repo.ListAccountsToClear(ctx, now.Add(-clearWindow))
	if err != nil {
		zlog.Error().Err(err).Msg("accounts: listing the accounts to clear failed; retried tomorrow")
	}
	for _, id := range toClear {
		if err := w.Clear(ctx, id); err != nil {
			zlog.Error().Err(err).Str("user_id", key(id)).Msg("accounts: clearing a deleted account failed; retried tomorrow")
		}
	}

	defer func() {
		if err := w.RemoveFiles(ctx); err != nil {
			zlog.Error().Err(err).Msg("accounts: removing the files deleted accounts left failed; retried tomorrow")
		}
	}()

	before := now.Add(-c.retention)
	old, err := c.repo.ListAccountsDeletedBefore(ctx, before)
	if err != nil {
		zlog.Error().Err(err).Msg("accounts: listing the accounts to purge failed; retried tomorrow")
		return
	}
	for _, id := range old {
		// Its row is what the rest is found and retried by, so it goes last.
		if err := w.Clear(ctx, id); err != nil {
			zlog.Error().Err(err).Str("user_id", key(id)).Msg("accounts: clearing an account to purge failed; retried tomorrow")
			continue
		}
		purged, err := c.repo.PurgeDeletedAccount(ctx, id, before)
		if err != nil {
			zlog.Error().Err(err).Str("user_id", key(id)).Msg("accounts: purging a deleted account failed; retried tomorrow")
			continue
		}
		if purged {
			audit.SuccessFromContext(ctx, audit.AccountExpire).Str("user_id", key(id)).Msg("deleted account purged")
		}
	}
}
