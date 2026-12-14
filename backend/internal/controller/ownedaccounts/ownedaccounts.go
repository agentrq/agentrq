// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package ownedaccounts is the set of accounts the cluster proxy routes to this
// instance, in cluster mode. An event for an account in the set has its
// subscribers here or nowhere, so it is never forwarded through the proxy.
package ownedaccounts

import (
	"strconv"
	"sync"
)

// Controller is the owned set. Accounts are keyed by their int64 id, which is
// what the proxy stamps in X-AgentRQ-Account.
type Controller interface {
	// Owns reports whether the proxy has routed the account here since its
	// last release.
	Owns(account int64) bool
	// Record adds an account the proxy routed here, calling the set's
	// onJoin when it was not in the set.
	Record(account int64)
	// Release drops an account the proxy moved elsewhere.
	Release(account int64)
	// Len is how many accounts are in the set.
	Len() int
}

type controller struct {
	mu       sync.RWMutex
	accounts map[int64]struct{}
	onJoin   func(account int64)
}

// New returns an empty set. onJoin, if not nil, runs once each time an
// account joins it, on the request that recorded it, outside the lock.
func New(onJoin func(account int64)) Controller {
	return &controller{accounts: map[int64]struct{}{}, onJoin: onJoin}
}

func (c *controller) Owns(account int64) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	_, ok := c.accounts[account]
	return ok
}

// Record runs on every routed request, so the common case, an account
// already in the set, takes only the read lock. The write lock checks again,
// so two first requests at once join the account once.
func (c *controller) Record(account int64) {
	if c.Owns(account) {
		return
	}
	c.mu.Lock()
	_, ok := c.accounts[account]
	c.accounts[account] = struct{}{}
	c.mu.Unlock()
	if !ok && c.onJoin != nil {
		c.onJoin(account)
	}
}

func (c *controller) Release(account int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.accounts, account)
}

func (c *controller) Len() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.accounts)
}

// ParseAccount reads an account key as the protocol writes it: a positive
// int64 in decimal, digits only.
func ParseAccount(s string) (int64, bool) {
	if s == "" || len(s) > 19 {
		return 0, false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}
