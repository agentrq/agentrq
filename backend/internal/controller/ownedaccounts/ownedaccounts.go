// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package ownedaccounts is the set of accounts the cluster proxy sends to this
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
	// Record adds an account the proxy routed here.
	Record(account int64)
	// Release drops an account that moved elsewhere.
	Release(account int64)
	// Len is how many accounts are in the set.
	Len() int
}

type controller struct {
	mu       sync.RWMutex
	accounts map[int64]struct{}
}

// New returns an empty set.
func New() Controller {
	return &controller{accounts: map[int64]struct{}{}}
}

func (c *controller) Owns(account int64) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	_, ok := c.accounts[account]
	return ok
}

// Record runs on every routed request, so the common case, an account
// already in the set, takes only the read lock.
func (c *controller) Record(account int64) {
	if c.Owns(account) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.accounts[account] = struct{}{}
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
