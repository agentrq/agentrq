// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"slices"
	"time"

	zlog "github.com/rs/zerolog/log"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

// maxUnheardVerdicts is how many a workspace keeps, for clients that never
// come back.
const maxUnheardVerdicts = 100

// heardAtOnce is how long an answer's card waits for the client to have it, as
// one that is there does well within it: later, the card is written twice.
const heardAtOnce = 250 * time.Millisecond

// unheardVerdict is an answer written to an MCP client that is not known to
// have it: a write to a dead connection succeeds too. It is written again as
// the session's next stream opens. Its card says that it is kept for the agent
// meanwhile, so that closing the task refuses it as it does one that waits.
type unheardVerdict struct {
	sessID         string
	taskID, cardID int64
	row            int64 // its tool_calls row, 0 for none
	call           *permissionCall
	heard          chan struct{} // closed once the client has it
	given          string        // the person's, or a rule's

	// Under confirmingMu.
	behavior string             // to be written next: a no, once an allow was refused
	wrote    string             // what was written last
	held     bool               // its card says that it is kept
	left     bool               // its task was moved or deleted
	sess     *mcp.ServerSession // where it was written last
	stream   uint64
}

// tellVerdict gives the connection waiting for a call its answer, and has an
// MCP client asked whether it has it.
func (ps *WorkspaceServer) tellVerdict(ctx context.Context, sessID string, call *permissionCall, behavior string) bool {
	sess := ps.mcpSession(sessID)
	if _, native := ps.agentLink(sessID); native || sess == nil || ps.waiting == nil {
		return ps.deliverVerdict(ctx, sessID, call.p, behavior)
	}
	taskID, cardID := ps.cardPlace(call)
	stream := sess.PushStream() // the one it is written on: v's moves on with the client
	v := &unheardVerdict{sessID: sessID, taskID: taskID, cardID: cardID, row: call.row, call: call, heard: make(chan struct{}), given: behavior, behavior: behavior, wrote: behavior, sess: sess, stream: stream}
	// Listed before it is written, or a stream opening meanwhile misses it.
	ps.confirmingMu.Lock()
	ps.unheard = append(ps.unheard, v)
	ps.unheard = ps.unheard[max(0, len(ps.unheard)-maxUnheardVerdicts):]
	ps.confirmingMu.Unlock()
	if !ps.deliverVerdict(ctx, sessID, call.p, behavior) {
		ps.forgetVerdicts(func(o *unheardVerdict) bool { return o == v }) // its call keeps it
		return false
	}
	ps.confirm(sess, sent{stream: stream, verdict: v})
	return true
}

// tellUnheard writes the answers a session's streams before this one may have
// lost.
func (ps *WorkspaceServer) tellUnheard(ctx context.Context, sessID string) {
	sess := ps.mcpSession(sessID)
	if sess == nil {
		return
	}
	stream := sess.PushStream()
	ps.confirmingMu.Lock()
	var lost []*unheardVerdict
	for _, v := range ps.unheard {
		if v.sessID == sessID && (v.sess != sess || v.stream != stream) {
			v.sess, v.stream = sess, stream
			lost = append(lost, v)
		}
	}
	ps.confirmingMu.Unlock()
	for _, v := range lost {
		behavior, ok := ps.answerNow(ctx, v)
		if ok && ps.deliverVerdict(ctx, sessID, v.call.p, behavior) {
			ps.confirm(sess, sent{stream: stream, verdict: v})
		}
	}
}

// answerNow is an unheard answer as it stands: an allow is a no once its task
// was closed, reopened since or not, deleted or moved away. False when it is to
// be told no more, or its task cannot be read, which leaves it for the next
// stream.
func (ps *WorkspaceServer) answerNow(ctx context.Context, v *unheardVerdict) (string, bool) {
	ps.confirmingMu.Lock()
	allowed := v.behavior == "allow"
	ps.confirmingMu.Unlock()
	refused, left := false, false
	if allowed && v.taskID != 0 {
		t, err := ps.getTask(ctx, v.taskID)
		if err != nil && !errors.Is(err, entity.ErrNotFound) {
			zlog.Warn().Err(err).Int64("task_id", v.taskID).Msg("could not read whether an answer still stands; the agent is told on its next stream")
			ps.confirmingMu.Lock()
			v.sess = nil
			ps.confirmingMu.Unlock()
			return "", false
		}
		left = err != nil
		refused = left || v.closedIn(t)
	}
	ps.confirmingMu.Lock()
	defer ps.confirmingMu.Unlock()
	if refused {
		v.behavior, v.left = "deny", left
	}
	v.wrote = v.behavior
	return v.behavior, slices.Contains(ps.unheard, v)
}

// refuseUnheard is a Stop: an allow that comes after it would run its command,
// and an agent told nothing would wait at its prompt.
func (ps *WorkspaceServer) refuseUnheard(taskID int64) {
	ps.confirmingMu.Lock()
	defer ps.confirmingMu.Unlock()
	for _, v := range ps.unheard {
		if v.taskID == taskID {
			v.behavior = "deny"
		}
	}
}

// closedIn reports whether closing its task t refused v: its card says so, and
// where a rule allowed it without one, the task does. A request may be asked,
// and allowed, on a task that was closed before it.
func (v *unheardVerdict) closedIn(t entity.Task) bool {
	if v.cardID == 0 {
		return isClosed(t)
	}
	return slices.ContainsFunc(t.Messages, func(m entity.Message) bool { return m.ID == v.cardID && cardOf(m).closedByTask() })
}

// awaitHeard is the answer to a call that has a card, unless its client has it
// or does so in a moment, to be said on its card.
func (ps *WorkspaceServer) awaitHeard(call *permissionCall) *unheardVerdict {
	ps.confirmingMu.Lock()
	i := slices.IndexFunc(ps.unheard, func(v *unheardVerdict) bool { return v.call == call && v.cardID != 0 })
	if i < 0 {
		ps.confirmingMu.Unlock()
		return nil
	}
	v := ps.unheard[i]
	ps.confirmingMu.Unlock()
	select {
	case <-v.heard:
		return nil
	case <-time.After(heardAtOnce):
	}
	ps.confirmingMu.Lock()
	defer ps.confirmingMu.Unlock()
	if !slices.Contains(ps.unheard, v) {
		return nil
	}
	v.held = true
	return v
}

// keptOnCard is called once the card of v says that v is kept: the client may
// have had it by then.
func (ps *WorkspaceServer) keptOnCard(ctx context.Context, v *unheardVerdict) {
	select {
	case <-v.heard:
		ps.unhold(ctx, v.taskID, v.cardID)
	default:
	}
}

// hears records that the client has an answer, given on another session too if
// it asked again there.
func (ps *WorkspaceServer) hears(ctx context.Context, v *unheardVerdict) {
	held := false
	ps.confirmingMu.Lock()
	told := slices.Contains(ps.unheard, v)
	if told {
		ps.unheard = slices.DeleteFunc(ps.unheard, func(o *unheardVerdict) bool {
			if o.call != v.call {
				return false
			}
			close(o.heard)
			held = held || o.held
			return true
		})
	}
	refused := v.given == "allow" && v.wrote == "deny"
	card, row := "deny", "denied"
	if v.left { // as a move says it on both
		card, row = "cancelled", "cancelled"
	}
	ps.confirmingMu.Unlock()
	if told && refused && v.row != 0 {
		ps.markRow(ctx, v.row, row)
	}
	switch {
	case !told || v.cardID == 0:
	case refused:
		_ = ps.patchMessage(ctx, v.taskID, v.cardID, map[string]any{"status": card, messageMetadataHeld: nil})
	case held:
		ps.unhold(ctx, v.taskID, v.cardID)
	}
}

// forgetVerdicts has the answers that which picks written no more: their
// request is closed.
func (ps *WorkspaceServer) forgetVerdicts(which func(*unheardVerdict) bool) {
	ps.confirmingMu.Lock()
	defer ps.confirmingMu.Unlock()
	ps.unheard = slices.DeleteFunc(ps.unheard, which)
}

// mcpSession is the MCP session with an id, or nil.
func (ps *WorkspaceServer) mcpSession(sessID string) *mcp.ServerSession {
	if ps.mcpServer == nil {
		return nil
	}
	for sess := range ps.mcpServer.Sessions() {
		if sess.ID() == sessID {
			return sess
		}
	}
	return nil
}
