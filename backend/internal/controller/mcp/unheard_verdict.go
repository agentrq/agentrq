// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"
	"time"

	zlog "github.com/rs/zerolog/log"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
)

// maxUnheardVerdicts is how many a workspace keeps, for clients that never
// come back.
const maxUnheardVerdicts = 100

// unheardVerdict is an answer written to an agent that is not known to have
// it: a write to a dead connection succeeds too. It is written again as the
// session's next stream opens, or a native agent's connection is back, and
// answerNow says what it is by then. Its card says that it is kept for the
// agent meanwhile, so that closing the task refuses it as it does one that
// waits.
type unheardVerdict struct {
	sessID         string // the MCP session, or the link
	requestID      string
	id             string // its own, for a native agent, which may use requestID again
	taskID, cardID int64
	row            int64           // its tool call's, 0 for none
	call           *permissionCall // nil for the answer to a question
	given          string          // the person's, or a rule's
	at             time.Time       // when it was given, zero when nobody wrote it down
	card           string          // what its card says for given
	closings       int             // of its task as it was given, for one without a card; else since its card

	saying    sync.Mutex // held while its card and its tool call are written
	rowDenied bool       // its tool call says refused, under saying

	// Under confirmingMu.
	behavior string             // to be written next: a no, once an allow was refused
	wrote    string             // what was written last
	held     bool               // its card says that it is kept
	told     bool               // the agent has it; listed until its card says so
	left     bool               // the agent withdrew its request before it had it
	void     bool               // its session asked something else under its id: never written
	why      string             // what became of its task, where its card does not say so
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

// tellVerdict gives the connection waiting for a call its answer, once its card
// says it, and has an MCP client asked whether it has it. An allow whose task
// is closed by then goes out as a no.
func (ps *WorkspaceServer) tellVerdict(ctx context.Context, sessID string, call *permissionCall, behavior string) bool {
	if call.lost != "" {
		behavior, call.answer = "deny", entity.PermissionVerdict{Behavior: "deny"} // refused as it was given before
	}
	v := &unheardVerdict{sessID: sessID, requestID: call.p.RequestID, call: call, row: call.row, given: behavior, at: call.answeredAt, card: call.answer.Behavior, closings: call.closings, sess: ps.mcpSession(sessID)}
	v.taskID, v.cardID = ps.cardPlace(call)
	if v.cardID != 0 {
		v.closings = 0 // none since its card was posted, whatever a rule counted before
	}
	link, native := ps.agentLink(sessID)
	_, confirms := link.(confirmingLink)
	var stream uint64
	p := call.p
	if native {
		v.id = "answer:" + strconv.FormatInt(ps.answers.Add(1), 10)
		p.AnswerID = v.id
	} else {
		if v.sess == nil || !v.sess.Streaming() {
			return false // nobody is there: the card goes on waiting
		}
		stream = v.sess.PushStream() // the one it is written on: v's moves on with the client
		confirms = ps.waiting != nil
	}
	v.stream = stream
	// Listed before it is written, or a stream opening meanwhile misses it, and
	// before its card says it, or a Stop does.
	told := false
	if confirms {
		ps.keepUnheard(v)
		defer func() {
			if !told { // its call keeps it
				ps.forgetVerdicts(func(o *unheardVerdict) bool { return o == v })
			}
		}()
	}
	lost, saved := ps.sayAnswer(ctx, call, confirms)
	if lost == "" && saved && confirms {
		lost = ps.stoppedSince(ctx, v, call)
	}
	if saved && lost == "" && !ps.askedOver(v) {
		ps.allowAlways(ctx, call) // before the agent goes on, and asks for the next like it
		if confirms {
			lost = ps.stoppedSince(ctx, v, call) // as the rule was saved
		}
	}
	if lost != "" {
		call.lost = lost
		ps.confirmingMu.Lock()
		v.given, v.card, v.behavior, v.wrote = "deny", "deny", "deny", "deny"
		ps.confirmingMu.Unlock()
	}
	if call.lost != "" {
		behavior = "deny"
	}
	told = saved && !ps.askedOver(v) && ps.deliverVerdict(ctx, sessID, p, behavior)
	if told && !native && confirms {
		ps.confirm(v.sess, sent{stream: stream, verdict: v})
	}
	return told
}

// askedOver reports whether the agent would take v for the answer to what it
// asked under its id since.
func (ps *WorkspaceServer) askedOver(v *unheardVerdict) bool {
	ps.confirmingMu.Lock()
	void := v.void
	ps.confirmingMu.Unlock()
	return void || ps.replaced(v.call)
}

// stoppedSince has the card of an answer just written on it be its answer's to
// change, unless a Stop came as it was written, which refuses it.
func (ps *WorkspaceServer) stoppedSince(ctx context.Context, v *unheardVerdict, call *permissionCall) string {
	ps.confirmingMu.Lock()
	stopped := permits(v.given) && !permits(v.behavior)
	v.held = call.marked
	ps.confirmingMu.Unlock()
	if !stopped {
		return ""
	}
	call.answer = entity.PermissionVerdict{Behavior: "deny"}
	if v.held {
		_ = ps.patchMessage(ctx, v.taskID, v.cardID, map[string]any{"status": "deny", messageMetadataClosed: taskStopped})
	}
	return taskStopped
}

// What a card says became of its task when no close of it says so: a Stop, or
// nobody can say.
const (
	taskStopped = "stopped"
	taskUnread  = "not readable"
	// taskArchived is no close of the task either: its workspace was archived.
	taskArchived = "in an archived workspace"
)

// archivedSince reports whether an allow for call, nil for the answer to a
// question, given at, no longer counts as its workspace was archived, taken out
// again since or not. This server's own reading goes on there. With an error
// the workspace cannot be read, and nobody can say.
func (ps *WorkspaceServer) archivedSince(ctx context.Context, call *permissionCall, at time.Time) (bool, error) {
	if call != nil && ps.ownReading(call.p) {
		return false, nil
	}
	if ps.checkArchived == nil {
		return ps.writable(ctx) != nil, nil
	}
	now, until, err := ps.checkArchived(ctx)
	return now || at.Before(until), err
}

// keepUnheard lists an answer until the agent has it.
func (ps *WorkspaceServer) keepUnheard(v *unheardVerdict) {
	v.behavior, v.wrote = v.given, v.given
	ps.confirmingMu.Lock()
	defer ps.confirmingMu.Unlock()
	ps.unheard = append(ps.unheard, v)
	// Those of a native agent's link end with it. One dropped before would go out
	// as it was given, whatever refused it since.
	over := -maxUnheardVerdicts
	for _, o := range ps.unheard {
		if o.sess != nil {
			over++
		}
	}
	ps.unheard = slices.DeleteFunc(ps.unheard, func(o *unheardVerdict) bool {
		if over <= 0 || o.sess == nil {
			return false
		}
		over--
		return true
	})
}

// keepAnswer is keepUnheard for a native agent's question, nil for one that was
// answered before: a second answer must not take the first one's place.
func (ps *WorkspaceServer) keepAnswer(requestID string, q askedQuestion, action string, at time.Time) *unheardVerdict {
	v := &unheardVerdict{sessID: q.link, requestID: requestID, taskID: q.taskID, cardID: q.cardID, given: action, at: at, card: action, held: true, behavior: action, wrote: action}
	ps.confirmingMu.Lock()
	defer ps.confirmingMu.Unlock()
	if slices.ContainsFunc(ps.unheard, func(o *unheardVerdict) bool { return o.sessID == v.sessID && o.requestID == requestID }) {
		return nil
	}
	ps.unheard = append(ps.unheard, v)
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
		if v.sessID == sessID && !v.told && !v.void && (v.sess != sess || v.stream != stream) {
			v.sess, v.stream = sess, stream
			lost = append(lost, v)
		}
	}
	ps.confirmingMu.Unlock()
	for _, v := range lost {
		behavior, ok, err := ps.answerNow(ctx, v)
		if err != nil {
			zlog.Warn().Err(err).Int64("task_id", v.taskID).Msg("could not read whether an answer still stands; the agent is told on its next stream")
		}
		// Not yet told, so this stream tells it once the account is open.
		kept := ok && permits(behavior) && ps.AccountClosed()
		if kept {
			ps.heldWhileClosed.Store(true)
		}
		if err != nil || kept {
			ps.confirmingMu.Lock()
			v.sess = nil
			ps.confirmingMu.Unlock()
		}
		if ok && !kept && ps.deliverVerdict(ctx, sessID, v.call.p, behavior) {
			ps.confirm(sess, sent{stream: stream, verdict: v})
		}
	}
}

// answerNow is an unheard answer as it stands, for an agent of any kind: one
// counts only while its task is open, so it is a no once the task was closed,
// reopened since or not, stopped, deleted or moved away, or in an archived
// workspace. False when it is to be
// told no more. With an error its task cannot be read, and nothing is to be
// told yet.
func (ps *WorkspaceServer) answerNow(ctx context.Context, v *unheardVerdict) (string, bool, error) {
	ps.confirmingMu.Lock()
	allowed := permits(v.behavior)
	ps.confirmingMu.Unlock()
	refused, why := false, ""
	if allowed {
		archived, err := ps.archivedSince(ctx, v.call, v.at)
		if err != nil {
			return "", false, err
		}
		if archived {
			refused, why = true, taskArchived
		}
	}
	if allowed && !refused && v.taskID != 0 {
		t, err := ps.getTask(ctx, v.taskID)
		refused = err != nil || v.closedIn(t)
		if posted := cardTime(t, v.cardID); !refused && (v.cardID == 0 || !posted.IsZero()) {
			// The card does not say so when the task was closed by a server of an
			// earlier release, or while the agent had the answer.
			var closings int
			closings, err = ps.closingsOf(ctx, v.taskID, posted)
			if refused = err != nil || closings != v.closings; refused && err == nil {
				why = taskClosedSince
			}
		}
		if err != nil && !errors.Is(err, entity.ErrNotFound) {
			return "", false, err
		}
	}
	ps.confirmingMu.Lock()
	defer ps.confirmingMu.Unlock()
	if refused {
		v.behavior, v.why = v.refusal(), why
	}
	v.wrote = v.behavior
	return v.behavior, ps.waitsUnheard(v) && !v.void, nil
}

// How often, and how long apart, a task is read before a native agent is told
// no for want of an answer: its connection waits meanwhile.
const (
	answerTries = 4
	answerAgain = 250 * time.Millisecond
)

// AnswerNow is answerNow for a native agent whose connection is back. Its next
// one may never come, so a task that cannot be read, or not before ctx ends,
// refuses.
func (ps *WorkspaceServer) AnswerNow(ctx context.Context, linkID, requestID string) (string, bool) {
	v := ps.unheardBy(linkID, requestID)
	if v == nil {
		return "", false
	}
	behavior, ok := ps.askNow(ctx, v)
	// A closed account's agent is allowed nothing, and what a native connection
	// sends again has to say something: an allow becomes a no.
	if permits(behavior) && ps.AccountClosed() {
		ps.confirmingMu.Lock()
		defer ps.confirmingMu.Unlock()
		v.behavior, v.wrote = v.refusal(), v.refusal()
		return v.behavior, ps.waitsUnheard(v)
	}
	return behavior, ok
}

func (ps *WorkspaceServer) askNow(ctx context.Context, v *unheardVerdict) (string, bool) {
	for try := 1; ; try++ {
		behavior, ok, err := ps.answerNow(ctx, v)
		if err == nil {
			return behavior, ok
		}
		if try == answerTries || ctx.Err() != nil {
			zlog.Warn().Err(err).Int64("task_id", v.taskID).Msg("could not read whether an answer still stands; the agent is told no")
			ps.confirmingMu.Lock()
			defer ps.confirmingMu.Unlock()
			v.behavior, v.wrote, v.why = v.refusal(), v.refusal(), taskUnread
			return v.behavior, true
		}
		select {
		case <-ctx.Done():
		case <-time.After(answerAgain):
		}
	}
}

// AgentHasAnswer records that a link's agent has the answer to its request. id
// is the answer's own, or the request's for the last answer to it.
func (ps *WorkspaceServer) AgentHasAnswer(ctx context.Context, linkID, id string) {
	if v := ps.unheardBy(linkID, id); v != nil {
		ps.hears(ctx, v)
	}
}

// AgentLeftRequest records that a link's agent withdrew its request as it was
// answered: it never gets the answer, and an allow is not one any more.
func (ps *WorkspaceServer) AgentLeftRequest(ctx context.Context, linkID, requestID string) {
	v := ps.unheardBy(linkID, requestID)
	if v == nil {
		return
	}
	ps.confirmingMu.Lock()
	if permits(v.behavior) {
		v.behavior, v.wrote, v.left = v.refusal(), v.refusal(), true
	} else {
		v.wrote = v.behavior // refused meanwhile, as by a Stop
	}
	ps.confirmingMu.Unlock()
	ps.hears(ctx, v)
}

// unheardBy is the answer of a session's with that id, or the last one to the
// request with it.
func (ps *WorkspaceServer) unheardBy(sessID, id string) *unheardVerdict {
	ps.confirmingMu.Lock()
	defer ps.confirmingMu.Unlock()
	for _, v := range slices.Backward(ps.unheard) {
		if v.sessID == sessID && (v.id == id || v.requestID == id) && !v.told {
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
	// Told apart before the cards are read: one its agent has by then says so.
	kept := ps.unheardWhere(func(v *unheardVerdict) bool { return v.taskID == taskID })
	for _, v := range kept {
		if permits(v.given) {
			ps.refuseKept(ctx, v, v.refusal(), taskStopped)
		}
	}
	t, err := ps.getTask(ctx, taskID)
	if err != nil {
		return // gone, or refused as it is told
	}
	for _, m := range t.Messages {
		c := cardOf(m)
		if !c.Held || !permits(c.Status) || slices.ContainsFunc(kept, func(v *unheardVerdict) bool { return v.cardID == m.ID }) {
			continue
		}
		refusal := "deny"
		if c.Type == messageTypeElicitation {
			refusal = "cancel"
		}
		_ = ps.patchMessage(ctx, taskID, m.ID, map[string]any{"status": refusal, messageMetadataClosed: taskStopped})
		if c.Type == messageTypePermission {
			ps.closeLeftRow(ctx, taskID, m.ID, "allowed", "denied")
		}
	}
}

// refuseUnheardOn has the answer kept on a card that was closed with its task
// be a no, and its tool call say so, though its agent may never come for it.
func (ps *WorkspaceServer) refuseUnheardOn(ctx context.Context, cardID int64, card string) {
	for _, v := range ps.unheardWhere(func(v *unheardVerdict) bool { return v.cardID == cardID && permits(v.behavior) }) {
		ps.refuseKept(ctx, v, card, "")
	}
}

// refuseKept has a kept answer be a no, and its tool call say so beside card,
// what its card says; with why it is written on the card too.
func (ps *WorkspaceServer) refuseKept(ctx context.Context, v *unheardVerdict, card, why string) {
	v.saying.Lock()
	defer v.saying.Unlock()
	ps.confirmingMu.Lock()
	kept, held := ps.waitsUnheard(v), v.held
	if kept {
		v.behavior = v.refusal()
	}
	ps.confirmingMu.Unlock()
	if !kept {
		return
	}
	if v.row != 0 {
		ps.markRow(ctx, v.row, rowOf(card))
		v.rowDenied = true
	}
	if why != "" && held && v.cardID != 0 {
		_ = ps.patchMessage(ctx, v.taskID, v.cardID, map[string]any{"status": card, messageMetadataClosed: why})
	}
}

// leaveUnheard ends the answers kept for a link that is gone. The tool call of
// one that another server refused says so here, as only this one knows it.
func (ps *WorkspaceServer) leaveUnheard(ctx context.Context, linkID string) {
	left := ps.unheardWhere(func(v *unheardVerdict) bool { return v.sessID == linkID })
	ps.forgetVerdicts(func(v *unheardVerdict) bool { return v.sessID == linkID })
	for _, v := range left {
		if c, _ := ps.cardNow(ctx, v.taskID, v.cardID); v.row != 0 && permits(v.given) && c.Status != "" && !permits(c.Status) {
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

// closedIn reports whether closing its task t, or a Stop, refused v: its card
// says so, which another server may have written; and where a rule
// allowed it without one, the task does. A request may be asked, and allowed, on
// a task that was closed before it.
func (v *unheardVerdict) closedIn(t entity.Task) bool {
	if v.cardID == 0 {
		return isClosed(t)
	}
	return slices.ContainsFunc(t.Messages, func(m entity.Message) bool {
		c := cardOf(m)
		return m.ID == v.cardID && (c.closedByTask() || c.Status != "pending" && !permits(c.Status))
	})
}

// closingsOf is how often a task was completed or rejected after a time.
func (ps *WorkspaceServer) closingsOf(ctx context.Context, taskID int64, since time.Time) (int, error) {
	if ps.closings == nil {
		return 0, nil
	}
	return ps.closings(ctx, taskID, since)
}

// SetClosings gives the server how often a task was completed or rejected after
// a time. Called before the server is handed out, never after.
func (ps *WorkspaceServer) SetClosings(read func(ctx context.Context, taskID int64, since time.Time) (int, error)) {
	ps.closings = read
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
				held = held || o.held
			}
		}
	}
	refused, allowed := v.refused(), permits(v.wrote)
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
	case allowed && v.rowDenied:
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
	update := map[string]any{messageMetadataHeld: nil, messageMetadataAnswered: nil}
	if !v.at.IsZero() && nativeRequest(v.requestID) { // only a native turn gives it again
		update[messageMetadataHad] = v.at
	}
	switch {
	case refused:
		update["status"] = ps.refusedAs(ctx, v)
		if v.why != "" {
			update[messageMetadataClosed] = v.why
		}
	case permits(v.card):
		update["status"], update[messageMetadataClosed] = v.card, nil
	}
	if ps.toldOnCard(ctx, v, update) {
		return
	}
	ps.toldAnswers.Store(v.cardID, true)
	// Left as it is, closing the task would take back what the agent has.
	ps.tryAgain("mcp: saying what an agent was told", func() bool { return ps.toldOnCard(ctx, v, update) })
}

// tryAgain has try run until it is true, for about an hour: a database may be
// away for longer than a moment, and what waits for it has nobody else.
func (ps *WorkspaceServer) tryAgain(what string, try func() bool) {
	wait, most := sayAgain, 30*sayAgain
	recovery.Go(what, func() {
		for range sayTries {
			select {
			case <-ps.stopping:
				return
			case <-time.After(wait):
			}
			if try() {
				return
			}
			wait = min(2*wait, most)
		}
	})
}

// sayTries is how often what failed is tried again, half a minute apart after
// the first few.
const sayTries = 125

// sayAgain is how long after a write of a card that failed the next one is, each
// time twice as long.
var sayAgain = time.Second

// toldOnCard writes update on a card, and is false for a write to try again.
func (ps *WorkspaceServer) toldOnCard(ctx context.Context, v *unheardVerdict, update map[string]any) bool {
	return written(ps.patchMessage(context.WithoutCancel(ctx), v.taskID, v.cardID, update))
}

// written is whether the write of a card ended in err for good: done, or
// refused as its task closed it or it is gone.
func written(err error) bool {
	var closed *entity.TaskClosedError
	return err == nil || errors.Is(err, entity.ErrNotFound) || errors.As(err, &closed)
}

// cardTime is when a card of a task was posted.
func cardTime(t entity.Task, cardID int64) (posted time.Time) {
	for _, m := range t.Messages {
		if m.ID == cardID {
			posted = m.CreatedAt
		}
	}
	return posted
}

// refusedAs is what the card of a refused answer says: a moved task's requests
// are cancelled, not denied, and so is one the agent withdrew.
func (ps *WorkspaceServer) refusedAs(ctx context.Context, v *unheardVerdict) string {
	if v.call != nil && v.left {
		return "cancelled"
	}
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
