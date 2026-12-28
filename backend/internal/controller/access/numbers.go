// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package access

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/controller/machine"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
)

// NumberStore keeps the accounts' numbers.
type NumberStore interface {
	RaiseAgentTokenNumber(ctx context.Context, userID int64, heardSince, calmSince time.Time, ask []int64) (int64, error)
	RaiseAgentTokenNumberSeen(ctx context.Context, userID int64, heardSince, calmSince time.Time, ask []int64, seen []base.Connection) (int64, error)
	AgentTokenNumber(ctx context.Context, userID int64) (int64, error)
	ListAgentTokenNumbers(ctx context.Context) (map[int64]int64, error)
}

// Numbers holds the accounts' numbers in memory, as every agent's request asks
// for one. A number only goes up, so a read that began before it was raised
// lowers nothing. It is auth.Numbers.
type Numbers struct {
	store NumberStore
	// OnRaise is told of each number learned to have gone up, before anything
	// reads it as raised. Set before first use.
	OnRaise func(userID int64)

	mu  sync.Mutex
	all map[string]*number
}

type number struct {
	n int64
	// raised is closed, and made anew, each time n goes up.
	raised chan struct{}
}

// NewNumbers returns the numbers of store, none of them read yet.
func NewNumbers(store NumberStore) *Numbers {
	return &Numbers{store: store, all: map[string]*number{}}
}

// of is the account's entry. The lock is held.
func (n *Numbers) of(account string) *number {
	e := n.all[account]
	if e == nil {
		e = &number{raised: make(chan struct{})}
		n.all[account] = e
	}
	return e
}

func (n *Numbers) Of(account string) int64 {
	n.mu.Lock()
	defer n.mu.Unlock()
	if e := n.all[account]; e != nil {
		return e.n
	}
	return 0
}

// Raised is auth.Numbers. A token made under than proves the account got
// there, whether that was read here or not: its holder is not told of the raise
// it was made after.
func (n *Numbers) Raised(account string, than int64) <-chan struct{} {
	n.learn(monoflake.IDFromBase62(account).Int64(), than)
	n.mu.Lock()
	defer n.mu.Unlock()
	e := n.of(account)
	if e.n <= than {
		return e.raised
	}
	gone := make(chan struct{})
	close(gone)
	return gone
}

func (n *Numbers) learn(userID, to int64) {
	n.mu.Lock()
	defer n.mu.Unlock()
	e := n.of(monoflake.ID(userID).String())
	if to <= e.n {
		return
	}
	if n.OnRaise != nil {
		n.OnRaise(userID)
	}
	e.n = to
	close(e.raised)
	e.raised = make(chan struct{})
}

// Read is the account's number as it is stored now: for what must not go by
// another server's raise being read late, as launching and stopping agents
// does.
func (n *Numbers) Read(ctx context.Context, account string) (int64, error) {
	userID := monoflake.IDFromBase62(account).Int64()
	to, err := n.store.AgentTokenNumber(ctx, userID)
	if err != nil {
		return 0, fmt.Errorf("read an account's number: %w", err)
	}
	n.learn(userID, to)
	return n.Of(account), nil
}

// Raise ends the tokens of every agent launched for userID so far: somebody
// who may have taken a copy no longer works on the account.
func (n *Numbers) Raise(ctx context.Context, userID int64, ask ...int64) error {
	to, err := n.store.RaiseAgentTokenNumber(ctx, userID, heardSince(), calmSince(), ask)
	return n.raised(ctx, userID, to, err)
}

// RaiseSeen is Raise that renews by itself only a machine still on a
// connection in seen.
func (n *Numbers) RaiseSeen(ctx context.Context, userID int64, ask []int64, seen []base.Connection) error {
	to, err := n.store.RaiseAgentTokenNumberSeen(ctx, userID, heardSince(), calmSince(), ask, seen)
	return n.raised(ctx, userID, to, err)
}

// raised learns a number this server has just raised.
func (n *Numbers) raised(ctx context.Context, userID, to int64, err error) error {
	if err != nil {
		return err
	}
	n.learn(userID, to)
	audit.SuccessFromContext(ctx, audit.AccountAgentTokensRevoke).Str("user_id", monoflake.ID(userID).String()).
		Int64("number", to).Msg("agent tokens retired")
	return nil
}

// RaiseIn is Raise as part of a write of the caller's, which raise does it in.
// This server learns the number at its next read, once that is committed.
func (n *Numbers) RaiseIn(ctx context.Context, userID int64, raise func(heardSince, calmSince time.Time) (int64, error)) error {
	to, err := raise(heardSince(), calmSince())
	if err != nil {
		return err
	}
	// Ahead of the commit, as holding needs no read: rolled back, the machines
	// are let in again when next checked.
	if n.OnRaise != nil {
		n.OnRaise(userID)
	}
	audit.SuccessFromContext(ctx, audit.AccountAgentTokensRevoke).Str("user_id", monoflake.ID(userID).String()).
		Int64("number", to).Msg("agent tokens retiring with the caller's write")
	return nil
}

// A machine renews by itself only if heard from since heardSince, and taken
// from no other socket since calmSince.
func heardSince() time.Time { return time.Now().Add(-machine.OnlineThreshold) }
func calmSince() time.Time  { return time.Now().UTC().Add(-machine.ContestedFor) }

// Load reads the numbers, before the first request and then by Start.
func (n *Numbers) Load(ctx context.Context) error {
	all, err := n.store.ListAgentTokenNumbers(ctx)
	if err != nil {
		return err
	}
	for userID, to := range all {
		n.learn(userID, to)
	}
	return nil
}

// Start reads them again every while, for what another server raised, until
// ctx is done. The channel it answers is closed once that has ended.
func (n *Numbers) Start(ctx context.Context, every time.Duration) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(every)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				n.Refresh(ctx)
			}
		}
	}()
	return done
}

// Refresh is Load where there is nobody to tell of a failure.
func (n *Numbers) Refresh(ctx context.Context) {
	defer recovery.Log("access: reading the accounts' numbers")
	if err := n.Load(ctx); err != nil && ctx.Err() == nil {
		zlog.Warn().Err(err).Msg("access: could not read the accounts' numbers; retried shortly")
	}
}
