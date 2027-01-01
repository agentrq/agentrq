// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package deletedaccounts is what happens after an account is deleted: its
// tokens stop working at once, and what a request under way wrote behind the
// deletion is deleted too.
package deletedaccounts

import (
	"context"
	"maps"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mustafaturan/monoflake"
	"github.com/robfig/cron/v3"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/data/writepass"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	svclog "github.com/agentrq/agentrq/backend/internal/service/log"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
)

const (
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
	// clearAgain is how long after its last clearing any deleted account is
	// cleared once more: an add-on linked since, or one that learned to
	// delete its rows, still holds some.
	clearAgain = 30 * 24 * time.Hour
	// daily is when Run runs, in UTC.
	daily = "30 0 * * *"
	// startDelay is when it first runs after a start: a server that is off
	// at that time every night has no other.
	startDelay = 5 * time.Minute
)

// Repository is what the controller reads.
type Repository interface {
	ListAccountsDeletedSince(ctx context.Context, since time.Time) ([]int64, error)
	ListAccountsToClear(ctx context.Context, since, clearedBefore time.Time) ([]int64, error)
}

// Work is what the controller has done elsewhere.
type Work struct {
	// Clear deletes what a deleted account still has: what was written
	// after its deletion, or all of it when that never finished.
	Clear func(ctx context.Context, userID int64) error
	// RemoveFiles removes the files deleted accounts left in storage.
	RemoveFiles func(ctx context.Context) error
	// EraseAdmins erases the addresses an older build kept of deleted
	// admins. Not once in a migration: an instance not yet upgraded writes
	// more behind it.
	EraseAdmins func(ctx context.Context) error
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
	// of, and calls Run soon and then once a day, until ctx is done. The
	// channel it answers is closed once all of that has ended.
	Start(ctx context.Context, w Work) <-chan struct{}
	// Run is the daily job: it clears the accounts whose data is still
	// there, and again those deleted lately and each other one monthly,
	// then removes the files left and the deleted admins' addresses.
	Run(ctx context.Context, w Work)
}

// Params are the controller's dependencies.
type Params struct {
	Repository Repository
	// RefreshEvery and Daily, a cron schedule, are the defaults when zero.
	RefreshEvery time.Duration
	Daily        string
	// Now is time.Now when nil.
	Now func() time.Time
}

type controller struct {
	repo         Repository
	refreshEvery time.Duration
	daily        string
	now          func() time.Time

	// ids is never changed once published: Add and a load each publish a new
	// one, under mu, so Has is one atomic read.
	mu  sync.Mutex
	ids atomic.Pointer[map[string]struct{}]
	// close is Work.Close once started, under mu too.
	close func(userID int64)
	// closing are the calls of close under way.
	closing sync.WaitGroup
}

// New returns the controller.
func New(p Params) Controller {
	c := &controller{repo: p.Repository, refreshEvery: p.RefreshEvery, daily: p.Daily, now: p.Now}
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
	// Only now, so what is closed cannot open again; and only the stop waits
	// for it, as an agent's connection may take seconds to end.
	if c.close != nil && len(heard) > 0 {
		close := c.close
		c.closing.Go(func() {
			for _, id := range heard {
				closeOne(close, id)
			}
		})
	}
}

// closeOne ends what one deleted account has open.
func closeOne(close func(int64), id int64) {
	defer recovery.Log("accounts: closing a deleted account")
	close(id)
}

func (c *controller) refresh(ctx context.Context) {
	defer recovery.Log("accounts: reading the deleted accounts")
	if err := c.Load(ctx); err != nil {
		zlog.Warn().Err(err).Msg("accounts: could not read the deleted accounts; retried shortly")
	}
}

func (c *controller) Load(ctx context.Context) error {
	ids, err := c.repo.ListAccountsDeletedSince(ctx, c.now().UTC().Add(-tokenWindow))
	c.mu.Lock()
	defer c.mu.Unlock()
	// What could be read counts, though the rest could not.
	c.publish(ids)
	return err
}

func (c *controller) Start(ctx context.Context, w Work) <-chan struct{} {
	c.mu.Lock()
	c.close = w.Close
	c.mu.Unlock()
	var running sync.WaitGroup
	done := make(chan struct{})
	running.Add(1)
	go func() {
		defer running.Done()
		tick, first := time.NewTicker(c.refreshEvery), time.NewTimer(startDelay)
		defer tick.Stop()
		defer first.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-first.C:
				running.Go(func() { c.Run(ctx, w) })
			case <-tick.C:
				// Those known stay known: only a newer deletion elsewhere is
				// missed until the next one.
				c.refresh(ctx)
			}
		}
	}()

	jobs := cron.New(cron.WithLogger(svclog.Cron{}), cron.WithLocation(time.UTC))
	if _, err := jobs.AddFunc(c.daily, func() { c.Run(ctx, w) }); err != nil {
		zlog.Error().Err(err).Msg("accounts: could not schedule the daily clearing of deleted accounts")
	}
	jobs.Start()
	running.Add(1)
	go func() {
		defer running.Done()
		<-ctx.Done()
		<-jobs.Stop().Done()
	}()
	go func() {
		defer close(done)
		running.Wait()
		c.mu.Lock()
		c.close = nil // so none begins while those begun are waited for
		c.mu.Unlock()
		c.closing.Wait()
	}()
	return done
}

// Run may run on every instance, and any number of times: clearing an account
// twice finds nothing the second time.
func (c *controller) Run(ctx context.Context, w Work) {
	defer recovery.Log("accounts: clearing the deleted accounts")
	end, ok := writepass.Begin(ctx)
	if !ok {
		return
	}
	defer end()
	now := c.now().UTC()
	toClear, err := c.repo.ListAccountsToClear(ctx, now.Add(-clearWindow), now.Add(-clearAgain))
	if err != nil {
		zlog.Error().Err(err).Msg("accounts: listing the accounts to clear failed; retried tomorrow")
	}
	// Told to stop, the rest is the next run's, and what the stop cut short is
	// no failure.
	for _, id := range toClear {
		if ctx.Err() != nil {
			break
		}
		if err := w.Clear(ctx, id); err != nil && ctx.Err() == nil {
			zlog.Error().Err(err).Str("user_id", key(id)).Msg("accounts: clearing a deleted account failed; retried tomorrow")
		}
	}
	if ctx.Err() != nil {
		return
	}
	if err := w.EraseAdmins(ctx); err != nil {
		zlog.Error().Err(err).Msg("accounts: erasing the deleted admins' addresses failed; retried tomorrow")
	}
	if err := w.RemoveFiles(ctx); err != nil {
		zlog.Error().Err(err).Msg("accounts: removing the files deleted accounts left failed; retried tomorrow")
	}
}
