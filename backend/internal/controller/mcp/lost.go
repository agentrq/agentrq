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
)

// A permission request is held in memory, so the server that stops serving its
// account forgets it: in cluster mode, as the account moves to another instance
// or this one is fenced. Its agent must hear of that, or it waits for ever. It
// is told by the server letting go, on the stream it still holds: a client that
// cannot reopen it at once gives up, and the next instance cannot reach it. It
// gets a no, never an answer given before, and one word on the task that nobody
// refused. With the database away it would ask again to nobody, so its stream is
// held until this instance serves again.

const lostWord = "AgentRQ lost a permission request of yours in an interruption, so it can no longer be answered. Nobody said no. Ask again if you still need it."

// ErrRequestLost refuses an answer to a request that was lost so, once its
// agent is told. It is shown to the person as it is.
const ErrRequestLost entity.AnswerRefusal = "This request was lost in an interruption, so your answer was not used. The agent was asked to ask again."

// messageMetadataAskedAgain marks an expired permission card whose agent was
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

// letGo closes a server this instance serves no longer, once its agents have
// heard what it forgets. It returns at once, as the caller may be fencing, with
// a channel closed once they have, or nil when there is nothing to tell.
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
		told := make(chan struct{})
		recovery.Go("mcp: telling agents what a server let go forgets", func() {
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
// those refused since the database was away, and not yet told, why.
func (ps *WorkspaceServer) tellLost(ctx context.Context) (lost []lostCard) {
	said := map[string]map[int64]bool{} // one word on a task to a session
	word := func(session string, taskID int64, text string) {
		if said[session][taskID] {
			return
		}
		if said[session] == nil {
			said[session] = map[int64]bool{}
		}
		said[session][taskID] = true
		chat := ""
		if taskID != 0 {
			chat = monoflake.ID(taskID).String()
		}
		ps.notifySession(ctx, session, "notifications/claude/channel", map[string]any{
			"content": text,
			"meta":    map[string]string{"chat_id": chat, "message_id": chat, "user": "agentrq", "ts": time.Now().Format(time.RFC3339)},
		})
	}
	// A native agent's request is taken over with its turn.
	for _, call := range ps.callsWhere(func(c *permissionCall) bool { return !nativeRequest(c.p.RequestID) }) {
		if !call.lock(ctx.Done()) {
			return lost
		}
		func() {
			defer call.unlock()
			// An answered one has its own way to the agent, and a session that
			// asked something else under the id would take this no for that.
			if call.end != callOpen || call.answer.Behavior != "" || ps.replaced(call) {
				return
			}
			session, _ := ps.waitsOn(call)
			taskID, cardID := ps.cardPlace(call)
			if !ps.deliverVerdict(ctx, session, call.p, "deny") {
				return // nobody to tell: its card waits, and an answer to it says this
			}
			word(session, taskID, lostWord)
			ps.endCall(call, callClosed)
			lost = append(lost, lostCard{taskID: taskID, cardID: cardID, row: call.row})
		}()
	}
	for taskID, c := range ps.takeChecks() {
		word(c.session, taskID, c.word)
	}
	return lost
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

// askAgain is for an answer to a request nobody here holds, whose card just
// closed: the agent gets a no and is told to ask again, now or once one is
// connected. It reports whether it is, which it is not for a task not ongoing
// or taken from its agent, nor while a request with the id waits.
func (ps *WorkspaceServer) askAgain(ctx context.Context, taskID int64, requestID string) bool {
	if len(ps.callsWhere(func(c *permissionCall) bool { return c.p.RequestID == requestID })) > 0 {
		return false
	}
	t, err := ps.taskRow(ctx, taskID)
	if err != nil || t.Status != "ongoing" || t.Assignee != "agent" {
		return false
	}
	if ps.mcpServer != nil {
		for sess := range ps.mcpServer.Sessions() {
			if sess.Streaming() && ps.runsAgent(clientInfoFrom(sess.InitializeParams()), t.ChosenAgentID) {
				ps.notifySession(ctx, sess.ID(), "notifications/claude/channel/permission", map[string]any{
					"request_id": requestID,
					"behavior":   "deny",
				})
			}
		}
	}
	ps.checkSoon(taskID, check{word: lostWord})
	ps.sendRefusalChecks(ctx)
	return true
}
