// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package link

import (
	"context"
	"time"

	"github.com/agentrq/agentrq/daemon/wire"
)

// askingAfter is how long a question waits on screen before the person is
// pointed at the terminal: long enough for one agentrqd answers itself.
// Variables only so a test need not wait them out.
var (
	askingAfter = 5 * time.Second
	askingPoll  = time.Second
)

// knownAs reports whether the backend was told on this connection that a
// session is asking, or that it is not, as asking says.
func knownAs(told map[uint64]bool, id uint64, asking bool) bool {
	was, ok := told[id]
	return ok && was == asking
}

// watchQuestions tells the backend when a session's agent has shown a question
// waiting for a person for askingAfter, and again when it no longer does, so a
// page can point the person at the terminal. A session that ends while asking
// is said to have stopped.
func (l *Link) watchQuestions(ctx context.Context, conn *Conn) {
	tick := time.NewTicker(askingPoll)
	defer tick.Stop()
	since := map[uint64]time.Time{}
	told := map[uint64]bool{}
	tell := func(id uint64, asking bool) {
		told[id] = asking
		if err := conn.Control(wire.Control{Op: wire.OpSessionAsking, Body: mustJSON(wire.SessionAsking{SessionID: id, Asking: asking})}); err != nil {
			l.Log.Debug("could not say whether a session is asking", "session", id, "error", err)
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		now := time.Now()
		live := map[uint64]bool{}
		for _, p := range l.streams.all() {
			id := p.SessionID
			live[id] = true
			if !p.Screen.Asking() {
				delete(since, id)
			} else if _, ok := since[id]; !ok {
				since[id] = now
			}
			// Told once on each connection, unknown before: the backend may
			// still hold what the last one said.
			start, ok := since[id]
			if asking := ok && now.Sub(start) >= askingAfter; !knownAs(told, id, asking) {
				tell(id, asking)
			}
		}
		for id, asking := range told {
			if live[id] {
				continue
			}
			if asking {
				tell(id, false)
			}
			delete(told, id)
			delete(since, id)
		}
	}
}
