// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package slack

import (
	"context"
	"sync"
	"time"

	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// What happens while an account is closed, such as a running turn asking for an
// approval, is kept, in this server's memory, and posted once it is open.

const (
	// closedLook is how often what is held looks whether it may be posted.
	closedLook = 2 * time.Second
	// maxHeld is how many events are held for one account.
	maxHeld = 500
	// postGap is between two held events: Slack takes about a message a second.
	postGap = time.Second
)

type held struct {
	mu sync.Mutex
	// of is by account. An account in it is behind: its events join the rest.
	of map[int64]*backlog
}

type backlog struct {
	events []entity.CRUDEvent
	// seen is the events held: each reads its rows anew, so one is enough.
	seen    map[heldKey]bool
	posting bool
}

type heldKey struct {
	action entity.Action
	id     int64
}

// hold keeps the event when its account is closed, or still has events held
// that it must follow, and reports whether it did.
func (c *controller) hold(userID int64, event entity.CRUDEvent) bool {
	c.held.mu.Lock()
	defer c.held.mu.Unlock()
	b := c.held.of[userID]
	if b == nil {
		if !c.accountClosed(userID) {
			return false
		}
		if c.held.of == nil {
			c.held.of = map[int64]*backlog{}
		}
		b = &backlog{seen: map[heldKey]bool{}}
		c.held.of[userID] = b
	}
	key := heldKey{event.Action, event.ResourceID}
	switch {
	case b.seen[key]:
	case len(b.events) >= maxHeld:
		zlog.Warn().Str("user_id", monoflake.ID(userID).String()).Msg("[slack] too much held for a closed account: an event is dropped")
	default:
		b.seen[key] = true
		b.events = append(b.events, event)
	}
	return true
}

// postHeld starts posting what is held for each account that is open again.
func (c *controller) postHeld(ctx context.Context) {
	c.held.mu.Lock()
	defer c.held.mu.Unlock()
	for userID, b := range c.held.of {
		if !b.posting && !c.accountClosed(userID) {
			b.posting = true
			c.tell("[slack] posting what was held", func() { c.post(ctx, userID, b) })
		}
	}
}

// post posts an account's held events one after another, until none is left or
// it is closed again.
func (c *controller) post(ctx context.Context, userID int64, b *backlog) {
	for {
		event, ok := c.next(ctx, userID, b)
		if !ok {
			return
		}
		// One on its way is finished: cut off, it may be posted and not recorded.
		c.handle(context.WithoutCancel(ctx), event, true)
		c.posted(userID, b, event)
		select {
		case <-ctx.Done():
		case <-time.After(postGap):
		}
	}
}

// next is the first held event, which stays until posted has seen it through.
func (c *controller) next(ctx context.Context, userID int64, b *backlog) (entity.CRUDEvent, bool) {
	c.held.mu.Lock()
	defer c.held.mu.Unlock()
	if len(b.events) == 0 {
		delete(c.held.of, userID)
		return entity.CRUDEvent{}, false
	}
	if ctx.Err() != nil || c.accountClosed(userID) {
		b.posting = false
		return entity.CRUDEvent{}, false
	}
	event := b.events[0]
	// Told again while it is posted, it is held again: its rows may have changed.
	delete(b.seen, heldKey{event.Action, event.ResourceID})
	return event, true
}

// posted drops the first held event, unless its account closed meanwhile:
// nothing is sent to a closed one, so it may not have gone.
func (c *controller) posted(userID int64, b *backlog, event entity.CRUDEvent) {
	c.held.mu.Lock()
	defer c.held.mu.Unlock()
	if c.accountClosed(userID) {
		b.seen[heldKey{event.Action, event.ResourceID}] = true
		return
	}
	b.events = b.events[1:]
}
