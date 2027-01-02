// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"slices"
	"time"

	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
)

// A message to a task not started yet never reaches the agent alone: it would
// be all the agent knows of the task, and what was written before it would
// come in the middle of the work on it. The whole task is offered in its place.
// Only what is written once the agent has that offer follows it by itself.

// offerStands is how long a task offered and not taken up is in the agent's
// hands: the poller repeats the offer before.
const offerStands = 2 * time.Minute

// offer is a not started task as it was last given to an agent.
type offer struct {
	at     time.Time
	to     string // the session, or the link
	stream uint64 // the push stream it went out on
	ids    []int64
	over   bool // taken up since, or called back
}

// early is a message to a task not started yet, as it would be pushed.
type early struct {
	ctx         context.Context
	taskID      int64
	id          int64
	content     string
	attachments []entity.Attachment
}

// offeringKey carries, on a push's context, the messages that an offer holds,
// or the one that follows it.
type offeringKey struct{}

// offerInstead has the task of a message offered whole, soon and in the order
// the messages came.
func (ps *WorkspaceServer) offerInstead(m early) {
	m.ctx = context.WithoutCancel(m.ctx)
	ps.offersMu.Lock()
	defer ps.offersMu.Unlock()
	ps.early = append(ps.early, m)
	if len(ps.early) == 1 {
		recovery.Go("mcp: offering a task written to", func() {
			ps.settled()
			looked := false
			ps.look(func() int64 { looked = true; ps.giveEarly(ps.takeEarly()); return 0 })
			if !looked {
				ps.takeEarly() // nothing is offered now: they come with the offer that is
			}
		})
	}
}

func (ps *WorkspaceServer) takeEarly() []early {
	ps.offersMu.Lock()
	defer ps.offersMu.Unlock()
	all := ps.early
	ps.early = nil
	return all
}

// giveEarly offers the tasks written to. Called by look.
func (ps *WorkspaceServer) giveEarly(messages []early) {
	for _, m := range messages {
		t, err := ps.getTask(m.ctx, m.taskID)
		if err != nil {
			zlog.Warn().Err(err).Int64("task_id", m.taskID).Msg("could not read a task written to: its message comes with the next offer")
			continue
		}
		held := ps.lastOffer(m.taskID)
		switch {
		case t.Status == "notstarted" && !ps.handed(m.taskID):
			// Refused, as with its agent busy or away, it is offered in its turn.
			if ps.pollTasks != nil && ps.IsAgentConnected() {
				ps.offerNext(ps.pollTasks, m.taskID)
			}
		case !slices.Contains(held.ids, m.id): // else the offer held it
			ps.SendChannelNotification(context.WithValue(m.ctx, offeringKey{}, []int64{m.id}), m.taskID, m.content, m.attachments...)
		}
	}
}

// noteOffer records that a push of a task not started went out.
func (ps *WorkspaceServer) noteOffer(ctx context.Context, taskID int64, to string, stream uint64) {
	ids, _ := ctx.Value(offeringKey{}).([]int64)
	now := time.Now()
	ps.offersMu.Lock()
	defer ps.offersMu.Unlock()
	for id, o := range ps.offers {
		if now.Sub(o.at) >= offerStands {
			delete(ps.offers, id)
		}
	}
	if o, ok := ps.offers[taskID]; ok && !o.over && o.to == to && o.stream == stream {
		ids = slices.Concat(o.ids, ids)
	}
	if ps.offers == nil {
		ps.offers = map[int64]offer{}
	}
	ps.offers[taskID] = offer{at: now, to: to, stream: stream, ids: ids}
}

// offerOver has the task's last offer count no more: put back later, the task
// is to be offered again.
func (ps *WorkspaceServer) offerOver(taskID int64) {
	ps.offersMu.Lock()
	defer ps.offersMu.Unlock()
	if o, ok := ps.offers[taskID]; ok {
		o.over = true
		ps.offers[taskID] = o
	}
}

func (ps *WorkspaceServer) lastOffer(taskID int64) offer {
	ps.offersMu.Lock()
	defer ps.offersMu.Unlock()
	return ps.offers[taskID]
}

// handed reports whether an agent still here has been offered the task, and
// has yet to take it up.
func (ps *WorkspaceServer) handed(taskID int64) bool {
	if _, held := ps.linkHolding(taskID); held {
		return true
	}
	o := ps.lastOffer(taskID)
	if o.to == "" || o.over || time.Since(o.at) >= offerStands || !ps.isStreaming(o.to) {
		return false
	}
	return ps.pushStreamOf(o.to) == o.stream // else it may have been lost with that one
}

// pushStreamOf is the push stream of a session, 0 for none.
func (ps *WorkspaceServer) pushStreamOf(sessID string) uint64 {
	if ps.mcpServer == nil {
		return 0
	}
	for sess := range ps.mcpServer.Sessions() {
		if sess.ID() == sessID {
			return sess.PushStream()
		}
	}
	return 0
}

// offering has ctx say that a push holds these messages.
func offering(ctx context.Context, messages []entity.Message) context.Context {
	ids := make([]int64, 0, len(messages))
	for _, m := range messages {
		ids = append(ids, m.ID)
	}
	return context.WithValue(ctx, offeringKey{}, ids)
}

// offeredTo is who has just been offered the task, "" for nobody: told again
// before it can answer, an agent does the task twice.
func (ps *WorkspaceServer) offeredTo(taskID int64) string {
	if l, held := ps.linkHolding(taskID); held {
		return l.ID()
	}
	if o := ps.lastOffer(taskID); time.Since(o.at) < ps.offerAgain && ps.handed(taskID) {
		return o.to
	}
	return ""
}

// settled waits until an agent that has just connected takes pushes: Claude
// Code drops what comes as its stream opens.
func (ps *WorkspaceServer) settled() {
	ps.streamingMu.RLock()
	left := ps.streamSettle - time.Since(ps.streamedAt)
	ps.streamingMu.RUnlock()
	if left <= 0 {
		return
	}
	select {
	case <-ps.done:
	case <-time.After(left):
	}
}

// messageOf is the one message a push carries, 0 for none, or for an offer.
func messageOf(ctx context.Context) int64 {
	if ids := agentlink.MessagesOf(ctx); len(ids) == 1 && ctx.Value(offeringKey{}) == nil {
		return ids[0]
	}
	return 0
}
