// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package bigwork gives out turns at work that takes much of a small server's
// memory: a whole account's data written to a file, or read from one.
package bigwork

import (
	"context"
	"runtime/debug"
	"time"
)

// gcPercent is how much garbage, in percent of what is in use, is let grow
// while such work runs; Go's own is 100.
const gcPercent = 20

// Turns are places, each held by one at a time.
type Turns struct{ held chan struct{} }

// New returns places for n at once.
func New(n int) *Turns { return &Turns{held: make(chan struct{}, n)} }

// Take waits up to wait for a place, 0 for as long as ctx lasts, and answers
// what gives it up again; false when there was none.
func (t *Turns) Take(ctx context.Context, wait time.Duration) (leave func(), ok bool) {
	if wait > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, wait)
		defer cancel()
	}
	select {
	case t.held <- struct{}{}:
		return func() { <-t.held }, true
	case <-ctx.Done():
		return nil, false
	}
}

// Lighter has garbage collected sooner until what it answers is called, which
// gives the memory back to the system. Only for who holds the one place there
// is: the setting is the whole server's.
func Lighter() (done func()) {
	before := debug.SetGCPercent(gcPercent)
	return func() {
		debug.SetGCPercent(before)
		debug.FreeOSMemory()
	}
}
