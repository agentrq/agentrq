// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package link

import (
	"slices"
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
	wait := live == nil || live.waiting
	if wait {
		l.owed = append(l.owed, sessions...)
	}
	l.mu.Unlock()
	if wait {
		return
	}
	defer l.Supervisor.Restoring()()
	for _, s := range sessions {
		l.Restore(live.ctx, live.conn, s)
	}
}

// takeOwed takes what waits to be started.
func (l *Link) takeOwed() []restore.Session {
	l.mu.Lock()
	defer l.mu.Unlock()
	owed := l.waitingLocked()
	l.Pending, l.owed = nil, nil
	return owed
}

// waitingLocked are this profile's sessions that nothing has started yet.
func (l *Link) waitingLocked() []restore.Session {
	return slices.DeleteFunc(slices.Concat(l.Pending, l.owed), func(s restore.Session) bool { return s.Profile != l.Profile })
}

// Waiting are the sessions of every link that nothing has started yet, for a
// restart to keep.
func (s *Siblings) Waiting() []restore.Session {
	s.mu.Lock()
	links := slices.Clone(s.links)
	s.mu.Unlock()
	var out []restore.Session
	for _, l := range links {
		l.mu.Lock()
		out = append(out, l.waitingLocked()...)
		l.mu.Unlock()
	}
	return out
}
