// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package webhook

import (
	"context"
	"encoding/json"
	"strconv"
	"sync"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	zlog "github.com/rs/zerolog/log"
	"golang.org/x/sync/singleflight"
)

const (
	// cacheTTL is how long a workspace's webhooks are matched from memory:
	// how soon one added on another instance is sent its first event.
	cacheTTL = 15 * time.Second
	// dispatchers turn events into deliveries; eventBuffer holds the
	// events waiting for one, so the bus is read as fast as it publishes.
	dispatchers = 4
	eventBuffer = 1024
)

// hookEntry is one of a workspace's webhooks that is on, for matching.
type hookEntry struct {
	id  int64
	sub subscription
}

// cacheEntry is what an event's workspace sends to: the workspace that
// owns the webhooks (a fork's parent for a fork), only its ID when it was
// deleted, and its webhooks that are on.
type cacheEntry struct {
	ws      model.Workspace
	hooks   []hookEntry
	expires time.Time
}

type fifoItem struct {
	key     int64
	expires time.Time
}

// hookCache holds each workspace's entry for a TTL. Every entry lives as
// long, so they expire in the order they were made: a FIFO queue, whose
// expired head is dropped on each read, bounds the map with no sweep.
// Concurrent misses of a workspace share one load.
type hookCache struct {
	ttl  time.Duration
	now  func() time.Time
	load func(ctx context.Context, workspaceID int64) (cacheEntry, error)

	mu     sync.Mutex
	m      map[int64]*cacheEntry
	fifo   []fifoItem
	flight singleflight.Group
}

func newHookCache(ttl time.Duration, now func() time.Time, load func(context.Context, int64) (cacheEntry, error)) *hookCache {
	return &hookCache{ttl: ttl, now: now, load: load, m: map[int64]*cacheEntry{}}
}

// get returns the entry of the workspace an event happened in.
func (h *hookCache) get(ctx context.Context, workspaceID int64) (*cacheEntry, error) {
	now := h.now()
	h.mu.Lock()
	h.expire(now)
	e, ok := h.m[workspaceID]
	h.mu.Unlock()
	if ok {
		return e, nil
	}
	v, err, _ := h.flight.Do(strconv.FormatInt(workspaceID, 10), func() (any, error) {
		// Detached, so one caller giving up does not fail the others.
		entry, err := h.load(context.WithoutCancel(ctx), workspaceID)
		if err != nil {
			return nil, err
		}
		entry.expires = h.now().Add(h.ttl)
		h.mu.Lock()
		h.m[workspaceID] = &entry
		h.fifo = append(h.fifo, fifoItem{workspaceID, entry.expires})
		h.mu.Unlock()
		return &entry, nil
	})
	if err != nil {
		return nil, err
	}
	return v.(*cacheEntry), nil
}

// expire drops the entries past their TTL; h.mu is held.
func (h *hookCache) expire(now time.Time) {
	i := 0
	for ; i < len(h.fifo) && !now.Before(h.fifo[i].expires); i++ {
		it := h.fifo[i]
		// A key forgotten and loaded again has a newer entry: keep it.
		if e, ok := h.m[it.key]; ok && e.expires.Equal(it.expires) {
			delete(h.m, it.key)
		}
	}
	if i > 0 {
		// Compact rather than reslice, so the spent head is freed.
		h.fifo = append(h.fifo[:0], h.fifo[i:]...)
	}
}

// forget drops the entries of a workspace's webhooks after a change on
// this instance, so it is matched from the change at once.
func (h *hookCache) forget(workspaceID int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for k, e := range h.m {
		if e.ws.ID == workspaceID {
			delete(h.m, k)
		}
	}
}

// loadHooks reads the entry of the workspace an event happened in.
func (c *controller) loadHooks(ctx context.Context, workspaceID int64) (cacheEntry, error) {
	ws, err := c.repo.SystemGetWorkspace(ctx, workspaceID)
	switch {
	case isNotFound(err):
		// Deleted: its webhooks stay until they are sent workspace.deleted.
		ws = model.Workspace{ID: workspaceID}
	case err != nil:
		return cacheEntry{}, err
	case ws.ContentID() != ws.ID:
		if ws, err = c.repo.SystemGetWorkspace(ctx, ws.ContentID()); err != nil {
			return cacheEntry{}, err
		}
	}
	rows, err := c.repo.ListWebhooks(ctx, ws.ID)
	if err != nil {
		return cacheEntry{}, err
	}
	e := cacheEntry{ws: ws}
	for _, w := range rows {
		if !w.Enabled {
			continue
		}
		var list []string
		_ = json.Unmarshal([]byte(w.Events), &list) // written by apply, a JSON list
		e.hooks = append(e.hooks, hookEntry{id: w.ID, sub: newSubscription(list)})
	}
	return e, nil
}

// subscribe reads the event bus into a buffer that the dispatchers drain.
func (c *controller) subscribe(ctx context.Context) error {
	res, err := c.pubsub.Subscribe(ctx, pubsub.SubscribeRequest{PubSubID: entity.PubSubTopicCRUD})
	if err != nil {
		return err
	}
	buf := make(chan entity.CRUDEvent, eventBuffer)
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		defer close(buf)
		for {
			select {
			case <-ctx.Done():
				return
			case msg, ok := <-res.Events:
				if !ok {
					return
				}
				// Most events are no webhook's: drop those before queueing.
				if ev, ok := msg.(entity.CRUDEvent); ok && eventOf(ev).typ != "" {
					select {
					case buf <- ev:
					case <-ctx.Done():
						return
					}
				}
			}
		}
	}()
	for range dispatchers {
		c.wg.Add(1)
		go func() {
			defer c.wg.Done()
			for ev := range buf {
				if err := c.dispatch(ctx, ev); err != nil {
					zlog.Error().Err(err).Str("action", ev.Action.String()).Int64("workspaceID", ev.WorkspaceID).
						Msg("[webhook] failed to queue an event")
				}
			}
		}()
	}
	return nil
}

// dispatch queues a delivery of an event to each of its workspace's
// webhooks that wants it.
func (c *controller) dispatch(ctx context.Context, ev entity.CRUDEvent) error {
	def := eventOf(ev)
	wsID := ev.WorkspaceID
	if wsID == 0 && (ev.ResourceType == entity.ResourcePano) {
		// A person's Pano edit names no workspace: the doc's does.
		id, err := c.repo.PanoDocWorkspace(ctx, ev.UserID, ev.ResourceID)
		if err != nil && !isNotFound(err) {
			return err
		}
		wsID = id
	}
	if wsID == 0 {
		return nil
	}
	entry, err := c.cache.get(ctx, wsID)
	if err != nil {
		return err
	}
	var targets []int64
	for _, h := range entry.hooks {
		if h.sub.wants(def.typ) {
			targets = append(targets, h.id)
		}
	}
	if len(targets) == 0 {
		return nil
	}
	now := c.now()
	// A fork's events are its parent's: workspaceId names the parent, and
	// forkId the fork the event happened in.
	data := map[string]any{
		"workspaceId": idString(entry.ws.ID),
		"actor":       actorName(ev.Actor),
		"origin":      ev.Origin.String(),
	}
	if entry.ws.ID != wsID {
		data["forkId"] = idString(wsID)
	}
	if ev.ResourceID != 0 {
		data["resourceId"] = idString(ev.ResourceID)
	}
	if c.snapshots != nil {
		key, val, err := c.snapshots.Snapshot(ctx, ev, entry.ws)
		if err != nil {
			return err
		}
		if key != "" {
			data[key] = val
		}
	}
	payload, err := envelope(def.typ, now, data)
	if err != nil {
		return err
	}
	ms := make([]message, len(targets))
	for i, id := range targets {
		ms[i] = message{id: c.ids.NextID(), webhookID: id, event: def.code, payload: payload}
	}
	return c.enqueue(ctx, ms, now)
}
