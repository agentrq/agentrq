// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package link

import (
	"slices"
	"sync"
	"time"

	"github.com/agentrq/agentrq/daemon/wire"
)

// unheard holds the last state reported of each session until a server is known
// to have read it: one killed first leaves the row as it was, "starting" say.
// Not longer: a server counts each report it reads.
type unheard struct {
	mu     sync.Mutex
	states map[uint64]unheardState
}

type unheardState struct {
	st wire.SessionState
	// at is when a connection took it, zero while none has.
	at time.Time
}

func newUnheard() *unheard { return &unheard{states: map[uint64]unheardState{}} }

func (u *unheard) keep(st wire.SessionState) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.states[st.SessionID] = unheardState{st: st}
}

// taken notes that a connection took st, unless a newer one replaced it.
func (u *unheard) taken(st wire.SessionState) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if k, ok := u.states[st.SessionID]; ok && k.st == st {
		u.states[st.SessionID] = unheardState{st: st, at: time.Now()}
	}
}

// heard forgets what was sent before at, when a ping since answered was.
func (u *unheard) heard(at time.Time) {
	u.mu.Lock()
	defer u.mu.Unlock()
	for id, k := range u.states {
		if !k.at.IsZero() && k.at.Before(at) {
			delete(u.states, id)
		}
	}
}

// again sends what is kept, only what no connection took if untaken, and stops
// at the first that is not sent.
func (u *unheard) again(untaken bool, send func(wire.SessionState) error) {
	u.mu.Lock()
	ids := make([]uint64, 0, len(u.states))
	for id := range u.states {
		ids = append(ids, id)
	}
	u.mu.Unlock()
	slices.Sort(ids)
	for _, id := range ids {
		u.mu.Lock()
		k, ok := u.states[id]
		u.mu.Unlock()
		if !ok || untaken && !k.at.IsZero() {
			continue
		}
		if send(k.st) != nil {
			return
		}
		u.taken(k.st)
	}
}

func (u *unheard) count() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.states)
}
