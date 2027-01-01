// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package closedaccounts holds which accounts an add-on says are closed. Every
// request asks, so each instance keeps the list in memory and reads it again
// now and then. It errs towards open: a list it cannot read closes nobody.
package closedaccounts

import (
	"context"
	"errors"
	"sync"
	"time"

	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
)

const (
	// markEvery is how soon an instance hears that the list is to be read
	// again, such as when an account was opened through another one.
	markEvery = 2 * time.Second
	// readEvery is how often the list is read otherwise: how long closing may
	// take.
	readEvery = 30 * time.Second
	// retryEvery is how often a list that could not be read is tried again.
	retryEvery = 10 * time.Second
	// readWait is how long a read is waited for.
	readWait = 2 * time.Second
	// keptFor is how long the last list read holds while none can be.
	keptFor = 5 * time.Minute
	// quickTries is how many times a moved mark's list is asked for at once,
	// before retryEvery.
	quickTries = 3
)

// Marks is the mark every instance watches: see repository/closedmarks.
type Marks interface {
	Read(ctx context.Context) (int64, error)
	Set(ctx context.Context, mark int64) error
}

// Params are the controller's dependencies.
type Params struct {
	// List is the add-on's: the ids of the closed accounts.
	List func(ctx context.Context) ([]int64, error)
	// Message, Pages and Open are the add-on's too: see addon.ClosedAccounts.
	Message     string
	Pages, Open []string
	Marks       Marks
	// NextMark is a value no earlier mark had.
	NextMark func() int64
	// MarkEvery, ReadEvery, RetryEvery, ReadWait and KeptFor are the defaults
	// when zero.
	MarkEvery, ReadEvery, RetryEvery, ReadWait, KeptFor time.Duration
	// Now is time.Now when nil.
	Now func() time.Time
}

// Accounts are the closed accounts. A nil one has none, as on a server with no
// add-on that closes any.
type Accounts struct {
	p Params

	mu     sync.Mutex
	closed map[int64]struct{}
	// readAt is when the list held was asked for; zero, never.
	readAt time.Time
	// watchers are told when their account closes.
	watchers map[int64]map[chan struct{}]struct{}

	// triedAt, failed, slow and mark are the loop's alone.
	triedAt         time.Time
	failed, slow    bool
	mark, triedMark int64
	// tries counts the reads of triedMark's list.
	tries int

	// asking is held by the one call of List under way. One that ignores the
	// end of its context must not be joined by more, each holding what it
	// holds, such as a database connection.
	asking chan struct{}
	// stopped is set as the server stops. Guarded by asking.
	stopped bool
}

// New returns the accounts, none of them closed until Start or Changed.
func New(p Params) *Accounts {
	def := func(d *time.Duration, v time.Duration) {
		if *d == 0 {
			*d = v
		}
	}
	def(&p.MarkEvery, markEvery)
	def(&p.ReadEvery, readEvery)
	def(&p.RetryEvery, retryEvery)
	def(&p.ReadWait, readWait)
	def(&p.KeptFor, keptFor)
	if p.Now == nil {
		p.Now = time.Now
	}
	return &Accounts{p: p, watchers: map[int64]map[chan struct{}]struct{}{}, asking: make(chan struct{}, 1)}
}

// Closed is whether the account is closed. Root's never is.
func (a *Accounts) Closed(userID int64) bool {
	if a == nil || userID == rootaccount.ID {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.has(userID)
}

// has is whether the list held, while it holds, names userID; a.mu held.
func (a *Accounts) has(userID int64) bool {
	_, ok := a.closed[userID]
	return ok && a.p.Now().Sub(a.readAt) <= a.p.KeptFor
}

// Watch is closed once the account is closed, at once if it is already, for a
// connection that stays open. It is forgotten when ctx ends. On a nil Accounts
// it is never closed.
func (a *Accounts) Watch(ctx context.Context, userID int64) <-chan struct{} {
	if a == nil || userID == rootaccount.ID {
		return nil
	}
	ch := make(chan struct{})
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.has(userID) {
		close(ch)
		return ch
	}
	if a.watchers[userID] == nil {
		a.watchers[userID] = map[chan struct{}]struct{}{}
	}
	a.watchers[userID][ch] = struct{}{}
	context.AfterFunc(ctx, func() {
		defer recovery.Log("accounts: forgetting a watcher")
		a.mu.Lock()
		defer a.mu.Unlock()
		delete(a.watchers[userID], ch)
		if len(a.watchers[userID]) == 0 {
			delete(a.watchers, userID)
		}
	})
	return ch
}

// Start reads the list, before the first request, and then keeps it current
// until ctx ends. The channel is closed once nothing of it runs, a List under
// way included.
func (a *Accounts) Start(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	if a == nil {
		close(done)
		return done
	}
	a.tick(ctx)
	recovery.Go("accounts: reading the closed ones", func() {
		defer close(done)
		ticker := time.NewTicker(a.p.MarkEvery)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				// A List under way may use what stops next, and none begins after.
				a.asking <- struct{}{}
				a.stopped = true
				<-a.asking
				return
			case <-ticker.C:
				a.tick(ctx)
			}
		}
	})
	return done
}

// Changed reads the list at once, and has every other instance on the database
// read it within MarkEvery. The add-on calls it once its change is committed.
func (a *Accounts) Changed(ctx context.Context) error {
	if a == nil {
		return nil
	}
	err := a.p.Marks.Set(ctx, a.p.NextMark())
	return errors.Join(err, a.read(ctx))
}

// tick reads the list when it is time to: the mark moved, the list is old, or
// the last read failed a while ago.
func (a *Accounts) tick(ctx context.Context) {
	defer recovery.Log("accounts: reading the closed ones")
	markCtx, cancel := context.WithTimeout(ctx, a.p.ReadWait)
	mark, err := a.p.Marks.Read(markCtx)
	cancel()
	// A mark that cannot be read moves nothing: the list is read in its time.
	moved := err == nil && mark != a.mark

	since := a.p.Now().Sub(a.triedAt)
	due := moved || since >= a.p.ReadEvery
	if a.failed {
		// A moved mark is worth asking again before RetryEvery, a few times.
		due = since >= a.p.RetryEvery || (moved && (mark != a.triedMark || a.tries < quickTries))
	}
	// An add-on that did not answer is given time.
	if !due || (a.slow && since < a.p.RetryEvery) {
		return
	}
	a.triedAt = a.p.Now()
	if moved {
		if mark != a.triedMark {
			a.triedMark, a.tries = mark, 0
		}
		a.tries++
	}
	err = a.read(ctx)
	if err != nil {
		zlog.Warn().Err(err).Msg("the add-on that closes accounts did not say which are closed")
	}
	a.failed, a.slow = err != nil, errors.Is(err, errSlow)
	if moved && err == nil {
		a.mark = mark
	}
}

// read asks the add-on for the list and holds its answer. It waits ReadWait
// for a call already under way to end, and as long for its own answer, though
// the add-on may go on.
func (a *Accounts) read(ctx context.Context) error {
	select {
	case a.asking <- struct{}{}:
	case <-time.After(a.p.ReadWait):
		return errSlow
	case <-ctx.Done():
		return ctx.Err()
	}
	if a.stopped {
		<-a.asking
		return errStopped
	}
	asked := a.p.Now()
	ctx, cancel := context.WithTimeout(ctx, a.p.ReadWait)
	answered := make(chan error, 1)
	recovery.Go("accounts: asking which are closed", func() {
		defer cancel()
		// Said even by a panic, or the caller would wait it out.
		var err error = errPanicked
		defer func() {
			<-a.asking
			answered <- err
		}()
		var ids []int64
		if ids, err = a.p.List(ctx); err == nil {
			a.hold(asked, ids)
		}
	})
	select {
	case err := <-answered:
		return err
	case <-ctx.Done():
		// The goroutine cancels too, so an answer may be there already.
		select {
		case err := <-answered:
			return err
		default:
			return errSlow
		}
	}
}

// hold keeps the list asked for at asked, unless it has taken too long to
// still hold, and tells the watchers of the accounts it closes.
func (a *Accounts) hold(asked time.Time, ids []int64) {
	closed := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		if id != rootaccount.ID {
			closed[id] = struct{}{}
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.p.Now().Sub(asked) > a.p.KeptFor {
		return
	}
	a.closed, a.readAt = closed, asked
	for id, watching := range a.watchers {
		if _, ok := closed[id]; !ok {
			continue
		}
		for ch := range watching {
			close(ch)
		}
		delete(a.watchers, id)
	}
}
