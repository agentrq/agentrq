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
	// rewordAfter is how soon a waiting question's changed text is sent again:
	// a dialog that redraws itself must not be sent every second.
	rewordAfter = 5 * time.Second
)

// said is what the backend was last told about one session.
type said struct {
	asking   bool
	question string
}

// worthTelling reports whether now is news to a backend told was, since ago,
// on this connection.
func worthTelling(was said, known bool, now said, since time.Duration) bool {
	return !known || was.asking != now.asking || was.question != now.question && since >= rewordAfter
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
	toldAt := map[uint64]time.Time{}
	tell := func(id uint64, what said) {
		told[id], toldAt[id] = what, time.Now()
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
			if what.asking && !l.streams.isSignIn(id) {
				what.question = p.Screen.Question()
			}
			if was, known := told[id]; worthTelling(was, known, what, now.Sub(toldAt[id])) {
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
			delete(toldAt, id)
			delete(since, id)
		}
	}
}
