// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
)

// A server's permission requests are forgotten with it, and its agents are told,
// with a no and never a held allow. After a move the next server tells them
// (tellLeft). With the database away the old one does, on the streams it holds:
// a client that cannot reopen one at once gives up and would wait for ever.

const lostWord = "AgentRQ lost a permission request of yours in an interruption, so it can no longer be answered. Nobody said no. Ask again if you still need it."

// ErrRequestLost refuses an answer to a request that was lost so. It is shown
// to the person as it is.
const ErrRequestLost entity.AnswerRefusal = "This request was lost in an interruption, so your answer was not used. The agent is told to ask again once it is connected."

// messageMetadataAskedAgain marks an expired permission card whose agent is
// told to ask again.
const messageMetadataAskedAgain = "askedAgain"

// letGoWait is how long a server let go may take to tell its agents before it
// ends their streams anyway.
var letGoWait = 10 * time.Second

// awayWait is how long a server let go with the database away keeps its
// agents' streams for it to be back, asked every awayTick. Another instance
// may serve them meanwhile, so not for long.
var (
	awayWait = time.Minute
	awayTick = 250 * time.Millisecond
)

// lostWriteWait is how long one try at closing such a card may take.
const lostWriteWait = 10 * time.Second

// lostCard is a card whose request a server let go has told its agent of.
type lostCard struct{ taskID, cardID, row int64 }

// letGo closes a server this instance lost with the database, once its agents
// have heard what it forgets. It returns at once, as the caller may be fencing, with
// a channel closed once they have and their cards were tried, or nil when
// there is nothing to tell.
func (ps *WorkspaceServer) letGo() <-chan struct{} {
	if !ps.owes() {
		ps.Close()
		return nil
	}
	ps.stopWork()
	done := make(chan struct{})
	recovery.Go("mcp: closing a server let go", func() {
		defer close(done)
		defer ps.Close()
		ps.awaitServing()
		ctx, cancel := context.WithTimeout(context.Background(), letGoWait)
		defer cancel()
		told, tried := make(chan struct{}), make(chan struct{})
		recovery.Go("mcp: telling agents what a server let go forgets", func() {
			defer close(tried)
			var lost []lostCard
			func() {
				defer close(told)
				lost = ps.tellLost(ctx)
			}()
			// Apart from the streams: what made the server let go may be the
			// database.
			for _, card := range lost {
				ps.expireLost(card)
			}
		})
		select {
		case <-told:
		case <-ctx.Done():
		}
		ps.Close()
		select {
		case <-tried:
		case <-ctx.Done():
		}
	})
	return done
}

// awaitServing waits while this instance is away from the database, so that
// what an agent asks again is heard. The server shutting down ends the wait.
func (ps *WorkspaceServer) awaitServing() {
	if ps.dbAway == nil {
		return
	}
	late := time.After(awayWait)
	// No ping meanwhile: its answer could not be taken, and the session would
	// be closed as dead.
	for ps.dbAway() {
		select {
		case <-ps.stopping:
			return
		case <-late:
			return
		case <-time.After(awayTick):
		}
	}
}

// owes reports whether an agent here waits to hear of something.
func (ps *WorkspaceServer) owes() bool {
	ps.checksMu.Lock()
	marked := len(ps.checks)
	ps.checksMu.Unlock()
	return marked > 0 || len(ps.callsWhere(func(*permissionCall) bool { return true })) > 0 ||
		len(ps.questionsWhere(func(q askedQuestion) bool { return q.link == "" })) > 0
}

// tellLost tells every MCP agent waiting here that its request is lost, and
// those a word is still owed to.
func (ps *WorkspaceServer) tellLost(ctx context.Context) (lost []lostCard) {
	said := map[string]map[int64]bool{} // one word on a task to a session
	word := func(session string, taskID int64, text string) bool {
		if !said[session][taskID] {
			if said[session] == nil {
				said[session] = map[int64]bool{}
			}
			said[session][taskID] = ps.say(ctx, session, taskID, text)
		}
		return said[session][taskID]
	}
	tell := func(call *permissionCall) {
		defer call.unlock()
		// An answered one has its own way to the agent, unless its allow never
		// went out, and a session that asked something else under the id would
		// take this no for that.
		if call.end != callOpen || call.answer.Behavior != "" && !call.unsaved || ps.replaced(call) {
			return
		}
		session, _ := ps.waitsOn(call)
		taskID, cardID := ps.cardPlace(call)
		// The word first: a stream may end between the two, and a no alone reads
		// as a person's. Where either fails the card waits, for the next server.
		if !word(session, taskID, lostWord) || !ps.deliverVerdict(ctx, session, call.p, "deny") {
			return
		}
		ps.endCall(call, callClosed)
		lost = append(lost, lostCard{taskID: taskID, cardID: cardID, row: call.row})
	}
	// Those being posted or answered come last, so that one stuck does not
	// keep the others from hearing. A native agent's request is taken over
	// with its turn.
	now := make(chan struct{})
	close(now)
	var busy []*permissionCall
	for _, call := range ps.callsWhere(func(c *permissionCall) bool { return !nativeRequest(c.p.RequestID) }) {
		if call.lock(now) {
			tell(call)
		} else {
			busy = append(busy, call)
		}
	}
	for taskID, session := range ps.takeChecks() {
		word(session, taskID, refusalCheck)
	}
	for _, call := range busy {
		if call.lock(ctx.Done()) {
			tell(call)
		}
	}
	return lost
}

// say sends a session AgentRQ's own word on a task.
func (ps *WorkspaceServer) say(ctx context.Context, session string, taskID int64, text string) bool {
	chat := ""
	if taskID != 0 {
		chat = monoflake.ID(taskID).String()
	}
	return ps.notifySession(ctx, session, "notifications/claude/channel", map[string]any{
		"content": text,
		"meta":    map[string]string{"chat_id": chat, "message_id": chat, "user": "agentrq", "ts": time.Now().Format(time.RFC3339)},
	})
}

// tellAgent sends the task's agent, over MCP, the word, if there is one, and
// then a no to the request. It reports whether a session took both: only then
// is a card left behind closed.
func (ps *WorkspaceServer) tellAgent(ctx context.Context, t entity.Task, requestID, word string) (told bool) {
	return len(ps.tellSessions(ctx, t, requestID, word)) > 0
}

// tellSessions is tellAgent, and returns for each session that took both how to
// wait until its client has them, which is false once it may not.
func (ps *WorkspaceServer) tellSessions(ctx context.Context, t entity.Task, requestID, word string) (took []func() bool) {
	if ps.mcpServer == nil {
		return nil
	}
	for sess := range ps.mcpServer.Sessions() {
		if _, streamless := sess.Streamless(); streamless || !ps.runsAgent(clientInfoFrom(sess.InitializeParams()), t.ChosenAgentID) {
			continue
		}
		stream := sess.PushStream()
		if word != "" && !ps.say(ctx, sess.ID(), t.ID, word) {
			continue
		}
		if ps.notifySession(ctx, sess.ID(), "notifications/claude/channel/permission", map[string]any{"request_id": requestID, "behavior": "deny"}) {
			took = append(took, func() bool {
				// As in confirm: a client that never answers has it, unless its
				// stream was replaced since.
				has := sess.Reach(context.Background(), ps.confirmTimeout) == nil || !sess.Answered()
				return has && sess.PushStream() == stream
			})
		}
	}
	return took
}

// tellLeft tells of the requests lost with the server that held them: after a
// move, or a death, that one says nothing. In cluster mode, at this server's
// first push stream, and again while a card still waits for its agent.
func (ps *WorkspaceServer) tellLeft(ctx context.Context) {
	if !ps.routed || ps.listTasks == nil || !ps.toldLeft.CompareAndSwap(false, true) {
		return
	}
	later := func(err error, taskID int64) {
		ps.toldLeft.Store(false)
		if err != nil {
			zlog.Warn().Err(err).Int64("task_id", taskID).Msg("could not look for the permission requests left behind")
		}
	}
	tasks, err := ps.ongoingTasks(ctx, 0)
	if err != nil {
		later(err, 0)
		return
	}
	for _, listed := range tasks {
		t, err := ps.getTask(ctx, listed.ID)
		if err != nil {
			later(err, listed.ID)
			continue
		}
		for _, m := range oldestFirst(t) {
			if c := cardOf(m); c.Type == messageTypePermission && c.Status == "pending" && !nativeRequest(c.RequestID) {
				// "allow", as nobody has refused: its agent may ask again.
				if _, waits := ps.closeAnsweredCard(ctx, entity.PermissionVerdict{TaskID: t.ID, CardID: m.ID, RequestID: c.RequestID, Behavior: "allow"}); waits {
					later(nil, t.ID)
				}
			} else if c.Type == messageTypePermission && c.Held && !nativeRequest(c.RequestID) && ps.tellAnswerLeft(ctx, t, m.ID) {
				later(nil, t.ID)
			}
		}
	}
}

// tellAnswerLeft tells an MCP agent of an answer that its server stored and
// then ended before the agent was known to have it: a no as it is, an allow as
// lost, since an agent that did get it is not to act on it twice unasked. It
// reports whether the card still waits for its agent. The card's call is filed
// meanwhile, as in closeLeftCard.
func (ps *WorkspaceServer) tellAnswerLeft(ctx context.Context, t entity.Task, cardID int64) (waits bool) {
	here := ps.unheardWhere(func(v *unheardVerdict) bool { return v.cardID == cardID })
	if _, told := ps.toldAnswers.Load(cardID); told || len(here) > 0 || ps.cardHeld != nil && ps.cardHeld(cardID) {
		return false
	}
	call, c, filed, err := ps.fileCardCall(ctx, t.ID, cardID)
	if !filed {
		return err != nil
	}
	defer call.unlock()
	defer ps.endCall(call, callClosed)
	if !c.Held { // the agent has it since
		return false
	}
	update := map[string]any{messageMetadataHeld: nil, messageMetadataAnswered: nil}
	wentOn := wentOn(t, cardID, c)
	lost, word := permits(c.Status) && !wentOn, ""
	if lost {
		word = lostWord
		maps.Copy(update, map[string]any{"status": "cancelled", messageMetadataExpired: true})
	}
	again := ps.callsWhere(func(o *permissionCall) bool { return o != call && o.p.RequestID == c.RequestID })
	var took []func() bool
	switch {
	case wentOn || slices.ContainsFunc(again, func(o *permissionCall) bool { return o.taskID == t.ID }):
		// A no would be for what it asks now.
	case len(again) > 0: // another agent's, which would take the no for its own
		ps.tellLeftAgain(30 * sayAgain)
		return false
	default:
		if took = ps.tellSessions(ctx, t, c.RequestID, word); len(took) == 0 {
			return true
		}
		if lost {
			update[messageMetadataAskedAgain] = true
		}
	}
	ps.toldAnswers.Store(cardID, true)
	write := func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), lostWriteWait)
		defer cancel()
		now, err := ps.getTask(ctx, t.ID)
		if err != nil {
			return errors.Is(err, entity.ErrNotFound)
		}
		i := slices.IndexFunc(now.Messages, func(m entity.Message) bool { return m.ID == cardID })
		if i < 0 || !cardOf(now.Messages[i]).Held || cardOf(now.Messages[i]).Status != c.Status {
			return true // closed with its task meanwhile
		}
		if !written(ps.patchMessage(ctx, t.ID, cardID, update)) {
			return false
		}
		if lost {
			ps.closeLeftRow(ctx, t.ID, cardID, "allowed", "cancelled")
		}
		return true
	}
	// Not waited for: this holds up the stream that opened.
	recovery.Go("mcp: closing the card of a lost answer", func() {
		has := len(took) == 0
		for _, reached := range took {
			has = reached() || has
		}
		if !has { // lost with its stream
			ps.toldAnswers.Delete(cardID)
			ps.tellLeftAgain(sayAgain)
			return
		}
		if !write() {
			ps.tryAgain("mcp: closing the card of a lost answer", write)
		}
	})
	return false
}

// tellLeftAgain looks for what was left behind once more, after wait.
func (ps *WorkspaceServer) tellLeftAgain(wait time.Duration) {
	recovery.Go("mcp: telling of a lost answer again", func() {
		select {
		case <-ps.stopping:
		case <-time.After(wait):
			ps.toldLeft.Store(false)
			ps.tellLeft(context.Background())
		}
	})
}

// wentOn reports whether the agent wrote in its task after the answer on the
// card c was given: it does not wait for that one. Another request says
// nothing, as an agent can have several open at once.
func wentOn(t entity.Task, cardID int64, c cardMetadata) bool {
	return !c.AnsweredAt.IsZero() && slices.ContainsFunc(t.Messages, func(m entity.Message) bool {
		other := cardOf(m).Type
		return m.ID != cardID && m.Sender == "agent" && m.CreatedAt.After(c.AnsweredAt) &&
			other != messageTypePermission && other != messageTypeElicitation
	})
}

// expireLost closes a card whose agent was told, so that it no longer asks the
// person.
func (ps *WorkspaceServer) expireLost(card lostCard) {
	row := func(ctx context.Context) {
		if card.row != 0 {
			ps.markRow(ctx, card.row, "cancelled")
		}
	}
	if card.cardID == 0 || ps.updateMessageMetadata == nil {
		row(context.Background())
		return
	}
	write := func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), lostWriteWait)
		defer cancel()
		done, there := ps.closeWaiting(ctx, card.taskID, card.cardID, map[string]any{
			"status": "cancelled", messageMetadataExpired: true, messageMetadataAskedAgain: true,
		})
		if there {
			// With the card, as the database that refused the one refuses both.
			row(ctx)
		}
		return done
	}
	if !write() {
		ps.tryAgain("mcp: closing the card of a lost request", write)
	}
}

// closeWaiting writes update on a card that still waits: another server may have
// closed it, or taken its answer, since. done is false for a write to try
// again, and there for a task that is gone too.
func (ps *WorkspaceServer) closeWaiting(ctx context.Context, taskID, cardID int64, update map[string]any) (done, there bool) {
	t, err := ps.getTask(ctx, taskID)
	if err != nil {
		return errors.Is(err, entity.ErrNotFound), false
	}
	for _, m := range t.Messages {
		if m.ID == cardID && cardOf(m).Status == "pending" && !written(ps.patchMessage(ctx, taskID, cardID, update)) {
			return false, false
		}
	}
	return true, true
}
