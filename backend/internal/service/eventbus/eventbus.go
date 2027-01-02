// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package eventbus provides a simple per-workspace SSE event broadcaster.
// Human clients subscribe to workspace events; the MCP layer publishes them.
package eventbus

import (
	"encoding/json"
	"slices"
	"sync"
	"sync/atomic"
)

// Event is a named payload pushed to SSE subscribers.
type Event struct {
	Type    string `json:"type"` // "task.created" | "reply.received" | "respond.ack"
	Payload any    `json:"payload"`
	// MessageID is the message a reply.received is about. The payload is the
	// whole task, read later: its last message may be a newer one.
	MessageID string `json:"messageId,omitempty"`
	// Scope is the group an event is shown in on the user's own account
	// stream, such as the team a teammate's task event belongs to. Its JSON
	// name stays teamId: pages read it, and in cluster mode instances of
	// either version read each other's events.
	Scope string `json:"teamId,omitempty"`
}

// workspaceSub is a stream on one workspace, and whose it is.
type workspaceSub struct {
	ch     chan []byte
	userID string
}

type Bus struct {
	mu            sync.RWMutex
	workspaceSubs map[int64][]workspaceSub // workspaceID → channels
	userSubs      map[string][]chan []byte // userID → channels
	// persons is who opened a stream of an account not their own.
	persons map[chan []byte]string
	// gone are the deleted ids CloseUser was told of: one that passed its
	// check just before must not subscribe just after.
	gone map[string]bool
	// forward takes a user's event when the user has no account stream
	// here; unset unless cluster mode is on. Atomic: it is set while
	// scheduled work may already publish.
	forward atomic.Pointer[forwarder]
}

// Forwarder sends events on to the instance that holds a user's pages, in
// cluster mode.
type Forwarder interface {
	// Elsewhere reports whether the user's pages may be open on another
	// instance.
	Elsewhere(userID string) bool
	// Offer takes an event, as its JSON, for a user with no account stream
	// here. It must never wait.
	Offer(workspaceID int64, userID string, data []byte)
}

// forwarder boxes a Forwarder for the atomic pointer.
type forwarder struct{ Forwarder }

func New() *Bus {
	return &Bus{
		workspaceSubs: make(map[int64][]workspaceSub),
		userSubs:      make(map[string][]chan []byte),
		persons:       make(map[chan []byte]string),
		gone:          make(map[string]bool),
	}
}

// Subscribe returns a channel that receives SSE-formatted data lines.
// personID is who is watching, and userID the account whose events these are.
// The caller must call Unsubscribe with the same channel when done.
func (b *Bus) Subscribe(workspaceID int64, personID, userID string) chan []byte {
	ch := make(chan []byte, 32)
	b.mu.Lock()
	if b.gone[personID] || b.gone[userID] {
		b.mu.Unlock()
		close(ch)
		return ch
	}
	if personID != userID {
		b.persons[ch] = personID
	}
	if workspaceID == 0 {
		b.userSubs[userID] = append(b.userSubs[userID], ch)
	} else {
		b.workspaceSubs[workspaceID] = append(b.workspaceSubs[workspaceID], workspaceSub{ch, userID})
	}
	b.mu.Unlock()
	return ch
}

// AnyUserSubscribed reports whether any account stream is open here.
func (b *Bus) AnyUserSubscribed() bool {
	b.mu.RLock()
	defer b.mu.RUnlock()
	for _, subs := range b.userSubs {
		if len(subs) > 0 {
			return true
		}
	}
	return false
}

// Listening reports whether an event for the user can reach a page: an
// account stream here, or in cluster mode one on another instance. Check
// it, not UserSubscribed, before building an event only to skip it.
func (b *Bus) Listening(userID string) bool {
	if f := b.forward.Load(); f != nil && f.Elsewhere(userID) {
		return true
	}
	return b.UserSubscribed(userID)
}

// AnyListening reports whether any page at all may be open: in cluster mode,
// on another instance too.
func (b *Bus) AnyListening() bool {
	return b.forward.Load() != nil || b.AnyUserSubscribed()
}

// UserSubscribed reports whether the user has an account stream open here.
func (b *Bus) UserSubscribed(userID string) bool {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.userSubs[userID]) > 0
}

// Unsubscribe removes the channel and closes it.
func (b *Bus) Unsubscribe(workspaceID int64, userID string, ch chan []byte) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.persons, ch)

	if workspaceID == 0 {
		subs := b.userSubs[userID]
		for i, s := range subs {
			if s == ch {
				b.userSubs[userID] = append(subs[:i], subs[i+1:]...)
				close(ch)
				return
			}
		}
	} else {
		subs := b.workspaceSubs[workspaceID]
		for i, s := range subs {
			if s.ch == ch {
				b.workspaceSubs[workspaceID] = append(subs[:i], subs[i+1:]...)
				close(ch)
				return
			}
		}
	}
}

// CloseUser ends every stream of the user's, on the account or a workspace,
// whether they watch or their account is watched: they are deleted, and a
// stream checks its session only when it opens.
func (b *Bus) CloseUser(userID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.gone[userID] = true
	ends := func(ch chan []byte, accountID string) bool {
		if accountID != userID && b.persons[ch] != userID {
			return false
		}
		delete(b.persons, ch)
		close(ch)
		return true
	}
	// An emptied list is dropped: its array may still hold a stream that left,
	// and what that one never read.
	for account, subs := range b.userSubs {
		if subs = slices.DeleteFunc(subs, func(ch chan []byte) bool { return ends(ch, account) }); len(subs) == 0 {
			delete(b.userSubs, account)
		} else {
			b.userSubs[account] = subs
		}
	}
	for id, subs := range b.workspaceSubs {
		if subs = slices.DeleteFunc(subs, func(s workspaceSub) bool { return ends(s.ch, s.userID) }); len(subs) == 0 {
			delete(b.workspaceSubs, id)
		} else {
			b.workspaceSubs[id] = subs
		}
	}
}

// Publish sends an event to all subscribers of the given workspace and the specific user's global stream.
func (b *Bus) Publish(workspaceID int64, userID string, evt Event) {
	b.publish(workspaceID, userID, evt, false)
}

// PublishTransient publishes an event the next one makes stale, like an
// answer still being written: it skips a subscriber whose channel is already
// half full, so a burst of them never takes the room a stored event needs.
func (b *Bus) PublishTransient(workspaceID int64, userID string, evt Event) {
	b.publish(workspaceID, userID, evt, true)
}

func (b *Bus) publish(workspaceID int64, userID string, evt Event, transient bool) {
	data, err := json.Marshal(evt)
	if err != nil {
		return
	}
	// A transient event is stale by the time another instance gets it.
	if b.deliver(workspaceID, userID, data, transient) || transient || userID == "" {
		return
	}
	if f := b.forward.Load(); f != nil {
		f.Offer(workspaceID, userID, data)
	}
}

// Forward hands f each event for a user with no account stream here, so
// another instance can deliver it. Cluster mode only.
func (b *Bus) Forward(f Forwarder) {
	b.forward.Store(&forwarder{f})
}

// Forwarding is whether a forwarder is set: only in cluster mode.
func (b *Bus) Forwarding() bool { return b.forward.Load() != nil }

// Deliver sends an event another instance forwarded, already JSON, to the
// subscribers here only: it is never forwarded again.
func (b *Bus) Deliver(workspaceID int64, userID string, data []byte) {
	b.deliver(workspaceID, userID, data, false)
}

// deliver sends data to the workspace's and the user's subscribers here,
// and reports whether the user has an account stream here.
func (b *Bus) deliver(workspaceID int64, userID string, data []byte, transient bool) bool {
	line := append([]byte("data: "), data...)
	line = append(line, '\n', '\n')

	b.mu.RLock()
	defer b.mu.RUnlock()

	// Send to specific workspace subscribers
	if workspaceID != 0 {
		for _, s := range b.workspaceSubs[workspaceID] {
			// One opened before the workspace was moved to another account is
			// still the last one's.
			if userID == "" || s.userID == userID {
				send(s.ch, line, transient)
			}
		}
	}

	// Also send to global subscribers for this user
	if userID == "" {
		return false
	}
	for _, ch := range b.userSubs[userID] {
		send(ch, line, transient)
	}
	return len(b.userSubs[userID]) > 0
}

// Broadcast sends an event to every stream open here, whoever's.
func (b *Bus) Broadcast(evt Event) {
	data, err := json.Marshal(evt)
	if err != nil {
		return
	}
	line := append(append([]byte("data: "), data...), '\n', '\n')
	b.mu.RLock()
	defer b.mu.RUnlock()
	for _, subs := range b.workspaceSubs {
		for _, s := range subs {
			send(s.ch, line, true)
		}
	}
	for _, subs := range b.userSubs {
		for _, ch := range subs {
			send(ch, line, true)
		}
	}
}

// send never blocks: a slow consumer misses the event.
func send(ch chan []byte, line []byte, transient bool) {
	if transient && len(ch) >= cap(ch)/2 {
		return
	}
	select {
	case ch <- line:
	default:
	}
}
