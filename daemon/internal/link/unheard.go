// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package link

import (
	"cmp"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/agentrq/agentrq/daemon/internal/supervisor"
	"github.com/agentrq/agentrq/daemon/wire"
)

// unheard holds the last state reported of each session until a server is known
// to have read it: one killed first leaves the row as it was, "starting" say.
// Not longer, nor sent twice on a connection: a server counts what it reads.
type unheard struct {
	// sending orders the reports, so none is sent after a newer one of its
	// session. Taken before mu.
	sending sync.Mutex
	mu      sync.Mutex
	states  map[uint64]unheardState
}

type unheardState struct {
	st wire.SessionState
	// at is when a connection took it, zero while none has.
	at time.Time
}

func newUnheard() *unheard { return &unheard{states: map[uint64]unheardState{}} }

func (u *unheard) set(st wire.SessionState, at time.Time) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.states[st.SessionID] = unheardState{st: st, at: at}
}

// report keeps st and sends it. Kept first: a connection that comes up once
// send has found none sends it then.
func (u *unheard) report(st wire.SessionState, send func(wire.SessionState) error) {
	u.sending.Lock()
	defer u.sending.Unlock()
	u.set(st, time.Time{})
	if send(st) == nil {
		u.set(st, time.Now())
	}
}

// again sends the kept states that which picks, after screens has sent the last
// screens kept with them, and stops at the first that is not sent.
func (u *unheard) again(screens func(), which func(unheardState) bool, send func(wire.SessionState) error) {
	u.sending.Lock()
	defer u.sending.Unlock()
	screens()
	u.mu.Lock()
	kept := slices.SortedFunc(maps.Values(u.states), func(a, b unheardState) int { return cmp.Compare(a.st.SessionID, b.st.SessionID) })
	u.mu.Unlock()
	for _, k := range kept {
		if !which(k) {
			continue
		}
		if send(k.st) != nil {
			return
		}
		u.set(k.st, time.Now())
	}
}

// heard forgets what was sent before at, when a ping since answered was.
func (u *unheard) heard(at time.Time) {
	u.mu.Lock()
	defer u.mu.Unlock()
	maps.DeleteFunc(u.states, func(_ uint64, k unheardState) bool { return !k.at.IsZero() && k.at.Before(at) })
}

func (u *unheard) count() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.states)
}

// sayAgain makes the reports no server is known to have read again on conn.
func (l *Link) sayAgain(conn *Conn, which func(unheardState) bool) {
	l.unheard.again(func() { l.streams.sendKept(conn.sendScreen) }, which, conn.sendState)
}

func ended(k unheardState) bool { return supervisor.State(k.st.State).Terminal() }
