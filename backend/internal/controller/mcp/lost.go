// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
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

// ErrRequestLost refuses an answer to a request that was lost so, once its
// agent is told. It is shown to the person as it is.
const ErrRequestLost entity.AnswerRefusal = "This request was lost in an interruption, so your answer was not used. The agent is told to ask again."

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
	return marked > 0 || len(ps.callsWhere(func(*permissionCall) bool { return true })) > 0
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
	for taskID, c := range ps.takeChecks() {
		if c.session != "" && len(c.deny) == 0 {
			word(c.session, taskID, c.word)
		} else if t, err := ps.taskRow(ctx, taskID); err == nil {
			ps.tellAgent(ctx, t, c.deny, c.word)
		}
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
// then a no to each request. It reports whether a session took it.
func (ps *WorkspaceServer) tellAgent(ctx context.Context, t entity.Task, requests []string, word string) (told bool) {
	if ps.mcpServer == nil {
		return false
	}
	for sess := range ps.mcpServer.Sessions() {
		if _, streamless := sess.Streamless(); streamless || !ps.runsAgent(clientInfoFrom(sess.InitializeParams()), t.ChosenAgentID) {
			continue
		}
		if word != "" {
			if !ps.say(ctx, sess.ID(), t.ID, word) {
				continue
			}
			told = true
		}
		for _, id := range requests {
			if ps.notifySession(ctx, sess.ID(), "notifications/claude/channel/permission", map[string]any{"request_id": id, "behavior": "deny"}) {
				told = true
			}
		}
	}
	return told
}

// tellLeft tells of the requests lost with the server that held them: after a
// move, or a death, that one says nothing. Once, at this server's first push
// stream, in cluster mode.
func (ps *WorkspaceServer) tellLeft(ctx context.Context) {
	if !ps.routed || ps.listTasks == nil || !ps.toldLeft.CompareAndSwap(false, true) {
		return
	}
	tasks, err := ps.ongoingTasks(ctx, 0)
	if err != nil {
		ps.toldLeft.Store(false) // listed again at the next stream
		zlog.Warn().Err(err).Msg("could not look for the permission requests left behind")
		return
	}
	for _, listed := range tasks {
		t, err := ps.getTask(ctx, listed.ID)
		if err != nil {
			zlog.Warn().Err(err).Int64("task_id", listed.ID).Msg("could not look for the permission requests left behind")
			continue
		}
		for _, m := range oldestFirst(t) {
			if c := cardOf(m); c.Type == messageTypePermission && c.Status == "pending" && !nativeRequest(c.RequestID) {
				// "allow", as nobody has refused: its agent may ask again.
				ps.closeAnsweredCard(ctx, entity.PermissionVerdict{TaskID: t.ID, CardID: m.ID, RequestID: c.RequestID, Behavior: "allow"})
			}
		}
	}
}

// expireLost closes a card whose agent was told, so that it no longer asks the
// person.
func (ps *WorkspaceServer) expireLost(card lostCard) {
	if card.row != 0 {
		ps.markRow(context.Background(), card.row, "cancelled")
	}
	if card.cardID == 0 || ps.updateMessageMetadata == nil {
		return
	}
	write := func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), lostWriteWait)
		defer cancel()
		t, err := ps.getTask(ctx, card.taskID)
		if err != nil {
			return errors.Is(err, entity.ErrNotFound)
		}
		// Only one still waiting: another server may have closed it since.
		for _, m := range t.Messages {
			if m.ID == card.cardID && cardOf(m).Status == "pending" {
				return written(ps.patchMessage(ctx, card.taskID, card.cardID, map[string]any{
					"status": "cancelled", messageMetadataExpired: true, messageMetadataAskedAgain: true,
				}))
			}
		}
		return true
	}
	if !write() {
		ps.tryAgain("mcp: closing the card of a lost request", write)
	}
}

// answerLost is for an answer to a request nobody here holds, whose card just
// closed: the agent gets a no, and after an allow the word to ask again, now or
// once one is connected. It reports whether it does, which it does not for a
// task not ongoing or taken from its agent, nor while a request with the id
// waits.
func (ps *WorkspaceServer) answerLost(ctx context.Context, taskID int64, requestID, behavior string) bool {
	if len(ps.callsWhere(func(c *permissionCall) bool { return c.p.RequestID == requestID })) > 0 {
		return false
	}
	t, err := ps.taskRow(ctx, taskID)
	if err != nil || t.Status != "ongoing" || t.Assignee != "agent" {
		return false
	}
	c := check{deny: []string{requestID}}
	if permits(behavior) {
		c.word = lostWord
	}
	ps.checkSoon(taskID, c)
	ps.sendRefusalChecks(ctx)
	return true
}
