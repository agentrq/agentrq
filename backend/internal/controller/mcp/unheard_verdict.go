// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"slices"
	"sync"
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

// unheardVerdict is an answer written to an agent that is not known to have
// it: a write to a dead connection succeeds too. It is written again as the
// session's next stream opens, or a native agent's connection is back, and
// answerNow says what it is by then. Its card says that it is kept for the
// agent meanwhile, so that closing the task refuses it as it does one that
// waits.
type unheardVerdict struct {
	sessID         string // the MCP session, or the link
	requestID      string
	taskID, cardID int64
	row            int64           // its tool call's, 0 for none
	call           *permissionCall // nil for the answer to a question
	heard          chan struct{}   // closed once the agent has it
	given          string          // the person's, or a rule's
	card           string          // what its card says for given
	closings       int             // of its task as it was given, for one without a card

	saying    sync.Mutex // held while its card and its tool call are written
	rowDenied bool       // its tool call says refused, under saying

	// Under confirmingMu.
	behavior string             // to be written next: a no, once an allow was refused
	wrote    string             // what was written last
	held     bool               // its card says that it is kept
	told     bool               // the agent has it; listed until its card says so
	sess     *mcp.ServerSession // where it was written last
	stream   uint64
}

// refusal is what the agent is told instead of an answer that counts no more.
func (v *unheardVerdict) refusal() string {
	if v.call == nil {
		return "cancel"
	}
	return "deny"
}

// permits reports whether an answer lets the agent go on with what it asked.
func permits(behavior string) bool { return verdictFor(behavior) == "allow" || behavior == "accept" }

// confirmingLink is a link that says once its agent has an answer, as
// AgentHasAnswer. Reaches is whether one given now goes out at once.
type confirmingLink interface{ Reaches() bool }

// tellVerdict gives the connection waiting for a call its answer, and has an
// MCP client asked whether it has it.
func (ps *WorkspaceServer) tellVerdict(ctx context.Context, sessID string, call *permissionCall, behavior string) bool {
	v := &unheardVerdict{sessID: sessID, requestID: call.p.RequestID, call: call, row: call.row, given: behavior, card: call.answer.Behavior, sess: ps.mcpSession(sessID)}
	v.taskID, v.cardID = ps.cardPlace(call)
	link, native := ps.agentLink(sessID)
	if _, confirms := link.(confirmingLink); native && !confirms || !native && (v.sess == nil || ps.waiting == nil) {
		return ps.deliverVerdict(ctx, sessID, call.p, behavior)
	}
	var stream uint64
	if !native {
		stream = v.sess.PushStream() // the one it is written on: v's moves on with the client
	}
	v.stream = stream
	// Listed before it is written, or a stream opening meanwhile misses it.
	ps.keepUnheard(v)
	if !ps.deliverVerdict(ctx, sessID, call.p, behavior) {
		ps.forgetVerdicts(func(o *unheardVerdict) bool { return o == v }) // its call keeps it
		return false
	}
	if !native {
		ps.confirm(v.sess, sent{stream: stream, verdict: v})
	}
	return true
}

// keepUnheard lists an answer until the agent has it.
func (ps *WorkspaceServer) keepUnheard(v *unheardVerdict) {
	v.heard = make(chan struct{})
	v.behavior, v.wrote = v.given, v.given
	ps.confirmingMu.Lock()
	defer ps.confirmingMu.Unlock()
	ps.unheard = append(ps.unheard, v)
	ps.unheard = ps.unheard[max(0, len(ps.unheard)-maxUnheardVerdicts):]
}

// keepAnswer is keepUnheard for a native agent's question.
func (ps *WorkspaceServer) keepAnswer(requestID string, q askedQuestion, action string) *unheardVerdict {
	v := &unheardVerdict{sessID: q.link, requestID: requestID, taskID: q.taskID, cardID: q.cardID, given: action, card: action, held: true}
	ps.keepUnheard(v)
	return v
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
		if v.sessID == sessID && !v.told && (v.sess != sess || v.stream != stream) {
			v.sess, v.stream = sess, stream
			lost = append(lost, v)
		}
	}
	ps.confirmingMu.Unlock()
	for _, v := range lost {
		behavior, ok, err := ps.answerNow(ctx, v)
		if err != nil {
			zlog.Warn().Err(err).Int64("task_id", v.taskID).Msg("could not read whether an answer still stands; the agent is told on its next stream")
			ps.confirmingMu.Lock()
			v.sess = nil
			ps.confirmingMu.Unlock()
		}
		if ok && ps.deliverVerdict(ctx, sessID, v.call.p, behavior) {
			ps.confirm(sess, sent{stream: stream, verdict: v})
		}
	}
}

// answerNow is an unheard answer as it stands, for an agent of any kind: one
// counts only while its task is open, so it is a no once the task was closed,
// reopened since or not, stopped, deleted or moved away. False when it is to be
// told no more. With an error its task cannot be read, and nothing is to be
// told yet.
func (ps *WorkspaceServer) answerNow(ctx context.Context, v *unheardVerdict) (string, bool, error) {
	ps.confirmingMu.Lock()
	allowed := permits(v.behavior)
	ps.confirmingMu.Unlock()
	refused := false
	if allowed && v.taskID != 0 {
		t, err := ps.getTask(ctx, v.taskID)
		if err == nil && v.cardID == 0 {
			var closings int
			closings, err = ps.closingsOf(ctx, v.taskID)
			refused = closings != v.closings
		}
		if err != nil && !errors.Is(err, entity.ErrNotFound) {
			return "", false, err
		}
		refused = refused || err != nil || v.closedIn(t)
	}
	ps.confirmingMu.Lock()
	defer ps.confirmingMu.Unlock()
	if refused {
		v.behavior = v.refusal()
	}
	v.wrote = v.behavior
	return v.behavior, ps.waitsUnheard(v), nil
}

// How often, and how long apart, a task is read before a native agent is told
// no for want of an answer: its connection waits meanwhile.
const (
	answerTries = 4
	answerAgain = 250 * time.Millisecond
)

// AnswerNow is answerNow for a native agent whose connection is back. Its next
// one may never come, so a task that cannot be read refuses.
func (ps *WorkspaceServer) AnswerNow(ctx context.Context, linkID, requestID string) (string, bool) {
	v := ps.unheardBy(linkID, requestID)
	if v == nil {
		return "", false
	}
	for try := 1; ; try++ {
		behavior, ok, err := ps.answerNow(ctx, v)
		if err == nil {
			return behavior, ok
		}
		if try == answerTries {
			zlog.Warn().Err(err).Int64("task_id", v.taskID).Msg("could not read whether an answer still stands; the agent is told no")
			ps.confirmingMu.Lock()
			defer ps.confirmingMu.Unlock()
			v.behavior, v.wrote = v.refusal(), v.refusal()
			return v.behavior, true
		}
		time.Sleep(answerAgain)
	}
}

// AgentHasAnswer records that a link's agent has the answer to its request.
func (ps *WorkspaceServer) AgentHasAnswer(ctx context.Context, linkID, requestID string) {
	if v := ps.unheardBy(linkID, requestID); v != nil {
		ps.hears(ctx, v)
	}
}

func (ps *WorkspaceServer) unheardBy(sessID, requestID string) *unheardVerdict {
	ps.confirmingMu.Lock()
	defer ps.confirmingMu.Unlock()
	for _, v := range slices.Backward(ps.unheard) {
		if v.sessID == sessID && v.requestID == requestID && !v.told {
			return v
		}
	}
	return nil
}

// refuseUnheard is a Stop: an allow that comes after it would run its command,
// and an agent told nothing would wait at its prompt. The cards say so at once,
// those of a turn on its way from another server too.
func (ps *WorkspaceServer) refuseUnheard(ctx context.Context, taskID int64) {
	ps.confirmingMu.Lock()
	for _, v := range ps.unheard {
		if v.taskID == taskID && permits(v.behavior) {
			v.behavior = v.refusal()
		}
	}
	ps.confirmingMu.Unlock()
	if ps.getTask == nil || ps.updateMessageMetadata == nil {
		return
	}
	t, err := ps.getTask(ctx, taskID)
	if err != nil {
		return // gone, or refused as it is told
	}
	for _, m := range t.Messages {
		if c := cardOf(m); c.Held && permits(c.Status) {
			refusal := "deny"
			if c.Type == messageTypeElicitation {
				refusal = "cancel"
			}
			_ = ps.patchMessage(ctx, taskID, m.ID, map[string]any{"status": refusal})
		}
	}
}

// refuseUnheardOn has the answer kept on a card that was closed with its task
// be a no, and its tool call say so, though its agent may never come for it.
func (ps *WorkspaceServer) refuseUnheardOn(ctx context.Context, cardID int64, card string) {
	for _, v := range ps.unheardWhere(func(v *unheardVerdict) bool { return v.cardID == cardID && permits(v.behavior) }) {
		ps.refuseKept(ctx, v, card)
	}
}

func (ps *WorkspaceServer) refuseKept(ctx context.Context, v *unheardVerdict, card string) {
	v.saying.Lock()
	defer v.saying.Unlock()
	ps.confirmingMu.Lock()
	kept := ps.waitsUnheard(v)
	if kept {
		v.behavior = v.refusal()
	}
	ps.confirmingMu.Unlock()
	if kept && v.row != 0 {
		ps.markRow(ctx, v.row, rowOf(card))
		v.rowDenied = true
	}
}

// leaveUnheard ends the answers kept for a link that is gone. The tool call of
// one that another server refused says so here, as only this one knows it.
func (ps *WorkspaceServer) leaveUnheard(ctx context.Context, linkID string) {
	left := ps.unheardWhere(func(v *unheardVerdict) bool { return v.sessID == linkID })
	ps.forgetVerdicts(func(v *unheardVerdict) bool { return v.sessID == linkID })
	for _, v := range left {
		if c := ps.cardNow(ctx, v.taskID, v.cardID); v.row != 0 && permits(v.given) && c.Status != "" && !permits(c.Status) {
			ps.markRow(ctx, v.row, rowOf(c.Status))
		}
	}
}

// waitsUnheard reports whether v is listed and its agent does not have it.
// Under confirmingMu.
func (ps *WorkspaceServer) waitsUnheard(v *unheardVerdict) bool {
	return !v.told && slices.Contains(ps.unheard, v)
}

// unheardWhere is the listed answers that which, called under confirmingMu,
// picks.
func (ps *WorkspaceServer) unheardWhere(which func(*unheardVerdict) bool) (picked []*unheardVerdict) {
	ps.confirmingMu.Lock()
	defer ps.confirmingMu.Unlock()
	for _, v := range ps.unheard {
		if which(v) {
			picked = append(picked, v)
		}
	}
	return picked
}

// closedIn reports whether closing its task t refused v: its card says so, and
// where a rule allowed it without one, the task does. A request may be asked,
// and allowed, on a task that was closed before it.
func (v *unheardVerdict) closedIn(t entity.Task) bool {
	if v.cardID == 0 {
		return isClosed(t)
	}
	return slices.ContainsFunc(t.Messages, func(m entity.Message) bool {
		c := cardOf(m)
		return m.ID == v.cardID && (c.closedByTask() || c.Held && !permits(c.Status))
	})
}

// closingsOf is how often a task was completed or rejected so far.
func (ps *WorkspaceServer) closingsOf(ctx context.Context, taskID int64) (int, error) {
	if ps.closings == nil {
		return 0, nil
	}
	return ps.closings(ctx, taskID)
}

// SetClosings gives the server how often a task was completed or rejected.
// Called before the server is handed out, never after.
func (ps *WorkspaceServer) SetClosings(read func(ctx context.Context, taskID int64) (int, error)) {
	ps.closings = read
}

// awaitHeard is the answer to a call that has a card, unless its agent has it
// or does so in a moment, to be said on its card. One without a card is told
// apart from an older answer by its task's closings.
func (ps *WorkspaceServer) awaitHeard(ctx context.Context, call *permissionCall) *unheardVerdict {
	ps.confirmingMu.Lock()
	i := slices.IndexFunc(ps.unheard, func(v *unheardVerdict) bool { return v.call == call })
	if i < 0 {
		ps.confirmingMu.Unlock()
		return nil
	}
	v := ps.unheard[i]
	ps.confirmingMu.Unlock()
	link, _ := ps.agentLink(v.sessID)
	if l, ok := link.(confirmingLink); !ok || l.Reaches() {
		select {
		case <-v.heard:
			return nil
		case <-time.After(heardAtOnce):
		}
	}
	if v.cardID == 0 {
		ps.countClosings(ctx, v)
		return nil
	}
	ps.confirmingMu.Lock()
	defer ps.confirmingMu.Unlock()
	if !ps.waitsUnheard(v) {
		return nil
	}
	v.held = true
	return v
}

// countClosings has v know its task's closings as it was given. A task closed
// by then refuses it, and so does one that cannot be read.
func (ps *WorkspaceServer) countClosings(ctx context.Context, v *unheardVerdict) {
	if v.taskID == 0 {
		return
	}
	closings, err := ps.closingsOf(ctx, v.taskID)
	ps.confirmingMu.Lock()
	defer ps.confirmingMu.Unlock()
	if v.closings = closings; err != nil {
		v.behavior = v.refusal()
	}
}

// keptOnCard is called once the card of v says that v is kept: the client may
// have had it by then.
func (ps *WorkspaceServer) keptOnCard(ctx context.Context, v *unheardVerdict) {
	select {
	case <-v.heard:
		ps.confirmingMu.Lock()
		refused := v.refused()
		ps.confirmingMu.Unlock()
		ps.sayTold(ctx, v, refused)
	default:
	}
}

// hears records that the client has an answer, given on another session too if
// it asked again there.
func (ps *WorkspaceServer) hears(ctx context.Context, v *unheardVerdict) {
	held := false
	ps.confirmingMu.Lock()
	told := ps.waitsUnheard(v)
	if told {
		for _, o := range ps.unheard {
			if !o.told && (o == v || o.call != nil && o.call == v.call) {
				o.told = true
				close(o.heard)
				held = held || o.held
			}
		}
	}
	refused := v.refused()
	ps.confirmingMu.Unlock()
	if !told {
		return
	}
	defer ps.forgetVerdicts(func(o *unheardVerdict) bool { return o == v || o.call != nil && o.call == v.call })
	v.saying.Lock()
	defer v.saying.Unlock()
	switch {
	case refused && v.row != 0:
		ps.markRow(ctx, v.row, rowOf(ps.refusedAs(ctx, v)))
	case !refused && v.rowDenied:
		ps.markRow(ctx, v.row, "allowed")
	}
	if v.cardID != 0 && (held || refused) {
		ps.sayTold(ctx, v, refused)
	}
}

// refused reports whether the agent was told no in place of the answer given.
// Under confirmingMu.
func (v *unheardVerdict) refused() bool { return permits(v.given) && !permits(v.wrote) }

// sayTold has a card say what its agent was told, whatever closed it or its
// task since: one write, as a close may come at the same moment.
func (ps *WorkspaceServer) sayTold(ctx context.Context, v *unheardVerdict, refused bool) {
	update := map[string]any{messageMetadataHeld: nil}
	if !refused {
		update["status"], update[messageMetadataClosed] = v.card, nil
	} else {
		update["status"] = ps.refusedAs(ctx, v)
	}
	_ = ps.patchMessage(ctx, v.taskID, v.cardID, update)
}

// refusedAs is what the card of a refused answer says: a moved task's requests
// are cancelled, not denied.
func (ps *WorkspaceServer) refusedAs(ctx context.Context, v *unheardVerdict) string {
	if v.call != nil && v.taskID != 0 {
		if _, err := ps.getTask(ctx, v.taskID); errors.Is(err, entity.ErrNotFound) {
			return "cancelled"
		}
	}
	return v.refusal()
}

// rowOf is what the tool call says beside a refused card.
func rowOf(card string) string {
	if card == "deny" {
		return "denied"
	}
	return "cancelled"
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
