// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package link

import (
	"sync"

	"github.com/agentrq/agentrq/daemon/internal/restore"
)

// Siblings are a daemon's links, one for each profile. They share its
// sessions, so each starts its own again when a restart is called off.
type Siblings struct {
	mu    sync.Mutex
	links []*Link
}

// Join adds l, before it runs.
func (s *Siblings) Join(l *Link) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.links = append(s.links, l)
	l.siblings = s
}

// peer is the link of profile, this one included; nil when there is none.
func (l *Link) peer(profile string) *Link {
	if profile == l.Profile {
		return l
	}
	if l.siblings == nil {
		return nil
	}
	l.siblings.mu.Lock()
	defer l.siblings.mu.Unlock()
	for _, p := range l.siblings.links {
		if p.Profile == profile {
			return p
		}
	}
	return nil
}

// bringBack starts sessions of this link's profile again, now or, between
// connections, on the next one.
func (l *Link) bringBack(sessions []restore.Session) {
	l.mu.Lock()
	live := l.live
	if live == nil {
		l.owed = append(l.owed, sessions...)
	}
	l.mu.Unlock()
	if live == nil {
		return
	}
	defer l.Supervisor.Restoring()()
	for _, s := range sessions {
		l.Restore(live.ctx, live.conn, s)
	}
}

func (l *Link) takeOwed() []restore.Session {
	l.mu.Lock()
	defer l.mu.Unlock()
	owed := l.owed
	l.owed = nil
	return owed
}
