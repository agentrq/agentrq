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

// said is what the backend was last told about one session.
type said struct {
	asking   bool
	question string
}

// knownAs reports whether the backend was told just this about a session on
// this connection.
func knownAs(told map[uint64]said, id uint64, now said) bool {
	was, ok := told[id]
	return ok && was == now
}

// watchQuestions tells the backend when a session's agent has shown a question
// waiting for a person for askingAfter, and again when it no longer does, so a
// page can point the person at the terminal. A session that ends while asking
// is said to have stopped.
func (l *Link) watchQuestions(ctx context.Context, conn *Conn) {
	tick := time.NewTicker(askingPoll)
	defer tick.Stop()
	since := map[uint64]time.Time{}
	told := map[uint64]said{}
	tell := func(id uint64, what said) {
		told[id] = what
		if err := conn.Control(wire.Control{Op: wire.OpSessionAsking, Body: mustJSON(wire.SessionAsking{SessionID: id, Asking: what.asking, Question: what.question})}); err != nil {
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
			what := said{asking: ok && now.Sub(start) >= askingAfter}
			if what.asking {
				what.question = p.Screen.Question()
			}
			if !knownAs(told, id, what) {
				tell(id, what)
			}
		}
		for id, was := range told {
			if live[id] {
				continue
			}
			if was.asking {
				tell(id, said{})
			}
			delete(told, id)
			delete(since, id)
		}
	}
}
