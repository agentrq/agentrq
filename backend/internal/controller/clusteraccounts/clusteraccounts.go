// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package clusteraccounts owns what a cluster instance holds for an account
// in its own memory, its native ACP links and MCP workspace servers, and
// letting go of it when the account moves: released by the cluster proxy,
// claimed by another instance, or dropped with every other account when
// this instance is fenced. All three end the same state, so they live
// together.
package clusteraccounts

import (
	"context"
	"slices"
	"sync/atomic"

	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
)

// ACP is the native ACP links held here: acpv1.Hub.
type ACP interface {
	Accounts() []string
	CloseAccount(userID, reason string) int
}

// MCP is the MCP workspace servers held here: mcp.Manager.
type MCP interface {
	Accounts() []string
	RemoveAccount(userID string) int
}

// Owned is the owned set, as letting go changes it. A port, wired in app,
// so no controller imports another.
type Owned interface {
	Release(account int64)
	// Fence empties the set and keeps it empty until Unfence, and returns
	// the accounts it dropped.
	Fence() []int64
	Unfence()
}

// Metrics counts releases.
type Metrics interface {
	Released(links, servers int)
}

// Params are what the controller lets go of, and what it tells.
type Params struct {
	ACP   ACP
	MCP   MCP
	Owned Owned
	// Forget drops what the notifier knows of an account that left the
	// owned set, so joining it again fences it again.
	Forget  func(account int64)
	Metrics Metrics
}

// Controller lets go of accounts.
type Controller interface {
	// Release lets go of an account that moved to another instance, and
	// returns how many links and servers it ended: internalapi's Release.
	Release(ctx context.Context, account int64) (links, servers int)
	// ClaimedAway lets go of an account another instance claimed, once the
	// notifier dropped it from the owned set and forgot it.
	ClaimedAway(account int64)
	// Fence drops every account; Unfence lets the owned set record them
	// again. Membership calls both.
	Fence()
	Unfence()
	// Fenced is whether this instance is out of the list in force: it then
	// owns no account and does no owner's work.
	Fenced() bool
	// Swept waits until what the last Fence lets go of is gone, or ctx ends.
	Swept(ctx context.Context)
}

type controller struct {
	p        Params
	fenced   atomic.Bool
	sweeping atomic.Bool
	// sweep is closed once the sweep it was made for has let go of everything.
	sweep atomic.Pointer[chan struct{}]
}

// New returns the controller.
func New(p Params) Controller {
	return &controller{p: p}
}

// Release ends the account's native ACP links as at shutdown, so no task is
// left blocked or told the connection was lost; stops its MCP workspace
// servers, so none polls or offers tasks here; and takes it out of the owned
// set, so the events made for it here go to the new owner, and forgets it,
// so joining it again fences it again.
func (c *controller) Release(_ context.Context, account int64) (int, int) {
	links, servers := c.letGo(account)
	c.p.Owned.Release(account)
	c.p.Forget(account)
	c.p.Metrics.Released(links, servers)
	zlog.Info().Int64("account", account).Int("acp_links", links).Int("mcp_servers", servers).Msg("[cluster] released an account")
	return links, servers
}

func (c *controller) ClaimedAway(account int64) {
	links, servers := c.letGo(account)
	zlog.Info().Int64("account", account).Int("acp_links", links).Int("mcp_servers", servers).Msg("[cluster] let go of an account another instance claimed")
}

// letGo ends the native ACP links of an account that moved to another
// instance, as at shutdown, and stops its MCP workspace servers, and returns
// how many of each it ended.
func (c *controller) letGo(account int64) (links, servers int) {
	userID := monoflake.ID(account).String()
	return c.p.ACP.CloseAccount(userID, "the account moved to another instance"), c.p.MCP.RemoveAccount(userID)
}

// Fence empties the owned set and keeps it empty, forgets the dropped
// accounts' notices as a release does, so one recorded again fences its
// notices anew, and lets go, in the background, of everything this instance
// holds for any account. Membership calls it again on every tick while
// fenced, so state a request already in flight made after a sweep goes with
// the next one: fenced, every account's state here is a stray.
func (c *controller) Fence() {
	c.fenced.Store(true)
	for _, account := range c.p.Owned.Fence() {
		c.p.Forget(account)
	}
	if c.sweeping.CompareAndSwap(false, true) {
		swept := make(chan struct{})
		c.sweep.Store(&swept)
		go func() {
			defer close(swept)
			defer c.sweeping.Store(false)
			c.releaseHeld()
		}()
	}
}

// Swept waits for the sweep under way, or ctx's end.
func (c *controller) Swept(ctx context.Context) {
	if swept := c.sweep.Load(); swept != nil {
		select {
		case <-*swept:
		case <-ctx.Done():
		}
	}
}

func (c *controller) Unfence() {
	c.p.Owned.Unfence()
	c.fenced.Store(false)
}

func (c *controller) Fenced() bool {
	return c.fenced.Load()
}

// releaseHeld ends every native ACP link and MCP workspace server here.
func (c *controller) releaseHeld() {
	accounts := c.p.ACP.Accounts()
	for _, userID := range c.p.MCP.Accounts() {
		if !slices.Contains(accounts, userID) {
			accounts = append(accounts, userID)
		}
	}
	for _, userID := range accounts {
		links := c.p.ACP.CloseAccount(userID, "this instance left the cluster")
		servers := c.p.MCP.RemoveAccount(userID)
		zlog.Info().Str("user_id", userID).Int("acp_links", links).Int("mcp_servers", servers).Msg("[cluster] fenced: let go of an account")
	}
}
