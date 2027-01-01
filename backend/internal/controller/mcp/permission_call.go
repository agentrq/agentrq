// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/data/column"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	svclog "github.com/agentrq/agentrq/backend/internal/service/log"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
)

// permissionCall is one permission request, from when an agent makes it until
// it is answered or closed. Whatever answers or closes it holds the call, never
// its request id: an agent may use an id again.
type permissionCall struct {
	p agentlink.PermissionRequest
	// filedAt is when it was asked for, here first: see askedAt.
	filedAt time.Time
	// busy holds a value while the call is asked, answered or closed.
	busy chan struct{}

	// Under busy.
	row    int64                    // its tool_calls row, 0 for none
	answer entity.PermissionVerdict // no Behavior: none yet
	marked bool                     // its card says that answer, written here
	// closings is how often its task had been closed as a rule allowed it, for
	// a call without a card, whose close says so.
	closings   int
	answeredAt time.Time // when answer was given
	// tried is the answeredAt of each answer its card may say although nobody
	// has it: the write was reported as failed, or could not be taken back.
	// More than one, as the card may still say an earlier of them.
	tried []time.Time
	// unsaved says that its allow could not be written on its card: it did not
	// go out.
	unsaved bool
	// ruled says that the rule of an "allow always" was saved: once, as the
	// person may have removed it since.
	ruled bool
	// lost is what became of its task before its allow went out, "" if nothing:
	// its agent was told no instead.
	lost string
	// refused says that answer is the server's no to a request nobody was
	// shown: asked again, it is put to the person instead.
	refused bool
	// stopped says that the call's task was moved or deleted: nothing more is
	// written on its card.
	stopped bool

	// Under the server's callsMu.
	taskID  int64
	cardID  int64  // its card's message id, 0 for none
	session string // the connection waiting for the answer
	key     string // agentKey of who asked last
	// wasOn are the tasks that other sessions it was asked on were on: see
	// eachAllows.
	wasOn []int64
	asks  int // how often it was asked, the last time by session
	// replacedAt is asks as its connection asked something else under its id.
	replacedAt int
	end        callEnd
}

// callEnd is how a call ended.
type callEnd uint8

const (
	callOpen     callEnd = iota
	callAnswered         // the connection waiting for it has the answer
	callClosed           // stopped, withdrawn or replaced
)

// lock waits for whoever has the call; false when gone closes first. A call
// nobody has is locked even then.
func (c *permissionCall) lock(gone <-chan struct{}) bool {
	select {
	case c.busy <- struct{}{}:
		return true
	default:
	}
	select {
	case c.busy <- struct{}{}:
		return true
	case <-gone:
		return false
	}
}

func (c *permissionCall) unlock() { <-c.busy }

// verdictFor is what the agent is told: "always" is between the person and the
// workspace's rules.
func verdictFor(behavior string) string {
	if behavior == "allow_always" {
		return "allow"
	}
	return behavior
}

func (ps *WorkspaceServer) callsWhere(which func(*permissionCall) bool) []*permissionCall {
	ps.callsMu.Lock()
	defer ps.callsMu.Unlock()
	var found []*permissionCall
	for _, c := range ps.calls {
		if which(c) {
			found = append(found, c)
		}
	}
	return found
}

// outstandingCalls are the calls a task is waiting on.
func (ps *WorkspaceServer) outstandingCalls(taskID int64) []*permissionCall {
	return ps.callsWhere(func(c *permissionCall) bool { return c.taskID == taskID })
}

// fileCall is the open call that p asks again, now waited on by session, or a
// new one, locked for its caller. ask counts the times it was asked, and filed
// says that the call is new: one read from its card was never asked here. older
// are other calls of the session under p's id: it could not tell their answers
// from this one's.
// With own, only a call of this same session is taken for it: one whose
// sender could not be checked must not get another's card.
// One that comes late on a lost session is filed for the one that replaced it,
// under the locks that what waits moves under, or it is left behind; not when
// that one asked something else under its id, which would get its answer.
func (ps *WorkspaceServer) fileCall(ctx context.Context, session string, taskID int64, p agentlink.PermissionRequest, own bool) (call *permissionCall, ask int, filed bool, older []*permissionCall) {
	on, _ := ps.mappedTask(session)
	same := func(c *permissionCall) bool {
		return c.p.SameCall(p) && (taskID == 0 || c.taskID == 0 || c.taskID == taskID)
	}
	ps.confirmingMu.Lock()
	defer ps.confirmingMu.Unlock()
	ps.callsMu.Lock()
	defer ps.callsMu.Unlock()
	now := ps.sessionNow(ctx, session)
	lastAnswer := func(v *unheardVerdict) bool { return v.sessID == now && v.requestID == p.RequestID }
	late := now != session && !slices.ContainsFunc(ps.calls, func(c *permissionCall) bool {
		return c.session == now && c.p.RequestID == p.RequestID && !same(c) && !c.isReplaced()
	}) && !slices.ContainsFunc(ps.unheard, func(v *unheardVerdict) bool {
		return lastAnswer(v) && !v.void && (v.call == nil || !same(v.call))
	})
	if late {
		session = now
	}
	for _, c := range ps.calls {
		switch {
		case c.p.RequestID != p.RequestID:
		case call == nil && same(c) && (!own || c.session == session):
			call = c
		case c.session == session:
			c.replacedAt = c.asks
			older = append(older, c)
		}
	}
	if call == nil {
		call = &permissionCall{p: p, filedAt: time.Now(), busy: make(chan struct{}, 1), taskID: taskID}
		call.busy <- struct{}{}
		ps.calls = append(ps.calls, call)
		filed = true
	}
	ps.leaveLastAnswer(session, p.RequestID, func(c *permissionCall) bool { return c == call })
	if call.taskID == 0 {
		call.taskID = taskID
	}
	if !filed && call.session != session {
		was, _ := ps.mappedTask(call.session)
		call.wasOn = append(call.wasOn, was)
	}
	call.session = session
	if key := agentKey(ctx); key != "" { // none for a sender not checked
		call.key = key
	}
	if late {
		call.wasOn = append(call.wasOn, on)
	}
	call.asks++
	return call, call.asks, filed, older
}

// waitsOn is the connection waiting for a call's answer, and how often the call
// was asked by then.
func (ps *WorkspaceServer) waitsOn(c *permissionCall) (session string, asks int) {
	ps.callsMu.Lock()
	defer ps.callsMu.Unlock()
	return c.session, c.asks
}

// replaced reports whether a call's connection asked something else under its id
// since: it would take an answer for that one's.
func (ps *WorkspaceServer) replaced(c *permissionCall) bool {
	ps.callsMu.Lock()
	defer ps.callsMu.Unlock()
	return c.isReplaced()
}

// isReplaced is replaced under callsMu.
func (c *permissionCall) isReplaced() bool { return c.replacedAt != 0 && c.replacedAt == c.asks }

// cardPlace is a call's task and card, 0 for one it has not.
func (ps *WorkspaceServer) cardPlace(c *permissionCall) (taskID, cardID int64) {
	ps.callsMu.Lock()
	defer ps.callsMu.Unlock()
	return c.taskID, c.cardID
}

func (ps *WorkspaceServer) placeCall(c *permissionCall, taskID, cardID int64) {
	ps.callsMu.Lock()
	defer ps.callsMu.Unlock()
	c.taskID, c.cardID = taskID, cardID
}

// awaitPosting waits for the calls that which picks and that have no card yet:
// one may be posting it.
func (ps *WorkspaceServer) awaitPosting(which func(*permissionCall) bool) {
	for _, c := range ps.callsWhere(func(c *permissionCall) bool { return c.cardID == 0 && which(c) }) {
		c.lock(nil)
		c.unlock()
	}
}

// endCall forgets a call, whose card must say so by now: a call this server does
// not know is read from its card.
func (ps *WorkspaceServer) endCall(c *permissionCall, end callEnd) {
	ps.callsMu.Lock()
	defer ps.callsMu.Unlock()
	ps.endCallLocked(c, end)
}

func (ps *WorkspaceServer) endCallLocked(c *permissionCall, end callEnd) {
	c.end = end
	ps.calls = slices.DeleteFunc(ps.calls, func(o *permissionCall) bool { return o == c })
}

// endIfAnswered ends a call whose answer was given at its asks-th asking; false
// when it was asked again since.
func (ps *WorkspaceServer) endIfAnswered(c *permissionCall, asks int) bool {
	ps.callsMu.Lock()
	defer ps.callsMu.Unlock()
	if c.asks != asks {
		return false
	}
	ps.endCallLocked(c, callAnswered)
	return true
}

// forgetLastAnswer is leaveLastAnswer for a request that is not filed yet. What
// else waits under its id is not answered from here on, and is the caller's to
// close: it may be on another session by the time the request is filed.
func (ps *WorkspaceServer) forgetLastAnswer(sessionID string, p agentlink.PermissionRequest) (replaced []*permissionCall) {
	ps.confirmingMu.Lock()
	defer ps.confirmingMu.Unlock()
	ps.callsMu.Lock()
	defer ps.callsMu.Unlock()
	for _, c := range ps.calls {
		if c.session == sessionID && c.p.RequestID == p.RequestID && !c.p.SameCall(p) {
			c.replacedAt = c.asks
			replaced = append(replaced, c)
		}
	}
	ps.leaveLastAnswer(sessionID, p.RequestID, func(c *permissionCall) bool { return c.p.SameCall(p) })
	return replaced
}

// leaveLastAnswer forgets the answers under the id of a request a session makes,
// which would take them for its own. One being given stays listed for a Stop to
// find, and is not sent unless its call is the one that same picks. Under
// confirmingMu and callsMu.
func (ps *WorkspaceServer) leaveLastAnswer(sessionID, requestID string, same func(*permissionCall) bool) {
	ps.unheard = slices.DeleteFunc(ps.unheard, func(v *unheardVerdict) bool {
		if v.sessID != sessionID || v.requestID != requestID || v.id != "" {
			return false
		}
		if v.call == nil || v.call.end != callOpen {
			return true
		}
		v.void = v.void || !same(v.call)
		return false
	})
}

// relayPermissionRequest is how an agent's permission request reaches the
// human: the auto-allow rules, a task's allow-all, the card and the tool_calls
// row. An MCP notification and a native link both come here.
//
// The same request arriving again means that the agent reconnected while it
// waits, not that it wants to ask twice.
func (ps *WorkspaceServer) relayPermissionRequest(ctx context.Context, sessionID string, p agentlink.PermissionRequest, client clientIdentity) {
	// Another request may have the id now, and must not get the last one's answer.
	// A native agent's says which answer it has, and may have the last one yet.
	replaced := ps.forgetLastAnswer(sessionID, p)
	taskID := ps.requestTask(ctx, sessionID, p)
	for ps.fileAndAsk(ctx, sessionID, taskID, p, replaced, client) {
		zlog.Info().Str("request_id", p.RequestID).Msg("a permission request was closed as it was asked again; asking anew")
	}
}

// fileAndAsk handles one asking; true when the call it asked again was closed
// meanwhile, and it is a new question now. replaced are calls to close with the
// older ones.
func (ps *WorkspaceServer) fileAndAsk(ctx context.Context, sessionID string, taskID int64, p agentlink.PermissionRequest, replaced []*permissionCall, client clientIdentity) (anew bool) {
	call, ask, filed, older := ps.fileCall(ctx, sessionID, taskID, p, false)
	asked, anew := ps.askFiled(ctx, call, ask, filed, append(older, replaced...), client)
	if asked {
		// For a switch to allow-all made on another server meanwhile.
		ps.recheckAllowAll(ctx, call)
	}
	return anew
}

// askFiled puts one asking of a filed call, and unlocks the call: asked reports
// that a person was asked, anew what fileAndAsk answers. A panic must leave
// neither the lock held, which every answer for the task would wait on, nor the
// agent waiting on a card nobody was shown.
func (ps *WorkspaceServer) askFiled(ctx context.Context, call *permissionCall, ask int, filed bool, older []*permissionCall, client clientIdentity) (asked, anew bool) {
	locked, done := filed, false
	defer func() {
		if !locked {
			return
		}
		defer call.unlock()
		if !done {
			ps.askCut(ctx, call, ask)
		}
	}()
	for _, c := range older {
		// Even as the connection ends: its card would stay open for good.
		ps.closeCall(context.WithoutCancel(ctx), c)
	}
	if !filed {
		zlog.Info().Str("request_id", call.p.RequestID).Msg("permission request asked again; its answer goes to the new session")
		call.lock(nil)
		locked = true
		ps.settleFromCard(ctx, call)
		if call.refused {
			call.refused, call.answer = false, entity.PermissionVerdict{}
		}
	}
	switch _, asks := ps.waitsOn(call); {
	case asks != ask: // asked once more since, and that one goes on
	case call.end == callClosed:
		anew = !ps.replaced(call)
	case call.end != callOpen:
	case call.answer.Behavior != "":
		_ = ps.giveKept(ctx, call)
	default:
		var err error
		// A withdrawn request, or one whose turn moves, is its link's to end.
		if asked, err = ps.askCall(ctx, call, client); err != nil && ctx.Err() == nil {
			ps.refuseUnasked(ctx, call, err)
		}
	}
	done = true
	return asked, anew
}

// askCut settles a call that a panic cut short as it was asked: it waits on its
// card when that was posted, and is refused otherwise, nobody having been asked.
// The caller has its lock.
func (ps *WorkspaceServer) askCut(ctx context.Context, call *permissionCall, ask int) {
	defer recovery.Log("mcp: ending a permission request cut short")
	if _, asks := ps.waitsOn(call); asks != ask || call.end != callOpen {
		return // asked once more since, or settled
	}
	taskID, cardID := ps.cardPlace(call)
	if cardID == 0 && taskID != 0 {
		// The card may be stored, its id lost with the panic.
		if t, err := ps.getTask(ctx, taskID); err == nil {
			cardID = openCard(t, call.p)
			ps.placeCall(call, taskID, cardID)
		}
	}
	if call.answer.Behavior == "" {
		if cardID != 0 {
			return
		}
		ps.refuseCut(ctx, call, taskID)
	}
	_ = ps.giveAnswer(ctx, call)
}

// refuseCut has the server refuse a call that nobody was shown, since an agent
// must never run what nobody allowed. Nothing records it as a person's no: the
// row says cancelled, and the task and the agent are told whose no it is.
func (ps *WorkspaceServer) refuseCut(ctx context.Context, call *permissionCall, taskID int64) {
	call.answer, call.refused = entity.PermissionVerdict{Behavior: "deny"}, true
	if call.row != 0 {
		ps.markRow(ctx, call.row, "cancelled")
		call.row = 0
	}
	ps.tellRefused(ctx, call, taskID)
}

// tellRefused says on the task, and to the asking agent, that the server's
// failure refused its request. A verdict carries no words of its own.
func (ps *WorkspaceServer) tellRefused(ctx context.Context, call *permissionCall, taskID int64) {
	// What failed may fail here too: the verdict still goes.
	defer recovery.Log("mcp: saying that a permission request was refused")
	text := fmt.Sprintf("The server failed while asking for permission to use %s, so nobody was asked. "+
		"The server refused the request; no person denied it. You may ask again.", call.p.ToolName)
	chat := ""
	if taskID != 0 {
		chat = monoflake.ID(taskID).String()
		if _, err := ps.reply(ctx, chat, text, nil, nil); err != nil {
			zlog.Error().Err(err).Int64("task_id", taskID).Msg("could not say on the task that a permission request was refused")
		}
	}
	session, _ := ps.waitsOn(call)
	if link, ok := ps.agentLink(session); ok {
		if taskID != 0 {
			link.DeliverTask(ctx, taskID, text)
		}
		return
	}
	// Not "human", as a message of the person's says.
	ps.notifySession(ctx, session, "notifications/claude/channel", map[string]any{
		"content": text,
		"meta":    map[string]string{"chat_id": chat, "message_id": chat, "user": "agentrq", "ts": time.Now().Format(time.RFC3339)},
	})
}

// ErrArchivedAnswer refuses an approval in an archived workspace. It is shown
// to the person as it is.
const ErrArchivedAnswer entity.AnswerRefusal = "This workspace is archived and read-only, so your answer was not used."

// archivedRefusalText says to an agent whose no its request got.
func archivedRefusalText(toolName string) string {
	return fmt.Sprintf("This workspace is archived and read-only, so the server refused the request to use %s; no person denied it.", toolName)
}

// answerArchived answers a call made in an archived workspace, where no one is
// asked: this server's own reading goes on, and the rest is refused. A card
// left waiting through a restart is closed with it. The caller has the call's
// lock.
func (ps *WorkspaceServer) answerArchived(ctx context.Context, call *permissionCall) {
	taskID, _ := ps.cardPlace(call)
	if taskID == 0 {
		session, _ := ps.waitsOn(call)
		taskID, _ = ps.guessTask(ctx, session)
	}
	if task, err := ps.getTask(ctx, taskID); err == nil {
		if cardID := openCard(task, call.p); cardID != 0 {
			ps.placeCall(call, taskID, cardID)
			ps.closeLeftRow(ctx, taskID, cardID, "pending", "cancelled")
		}
	}
	if !ps.ownReading(call.p) {
		session, _ := ps.waitsOn(call)
		ps.markUnaskedRow(ctx, call, "cancelled")
		ps.refuseArchived(ctx, call)
		if taskID != 0 { // archived on another server, unheard here
			ps.endTurnLater(ctx, session, taskID, ps.stopArchived)
		}
		return
	}
	ps.markUnaskedRow(ctx, call, "auto_allowed")
	call.answer = entity.PermissionVerdict{Behavior: "allow"}
	_ = ps.giveAnswer(ctx, call)
}

// markUnaskedRow moves on the row a call came with, which otherwise says that
// it waits for a person, as nobody will be asked.
func (ps *WorkspaceServer) markUnaskedRow(ctx context.Context, call *permissionCall, status string) {
	if row := cmp.Or(call.row, call.p.ToolCallRowID); row != 0 {
		ps.markRow(ctx, row, status)
		call.row = 0
	}
}

// ownReading is whether p asks for an action of this server that changes
// nothing. The action is read from the preview, so one cut short is not.
func (ps *WorkspaceServer) ownReading(p agentlink.PermissionRequest) bool {
	name, own := ps.ownToolName(p.ToolName)
	if !own {
		return false
	}
	if name == "help" {
		return true
	}
	var in struct {
		Action string `json:"action"`
	}
	if json.Unmarshal([]byte(p.InputPreview), &in) != nil {
		return false
	}
	return slices.ContainsFunc(ps.tools(), func(t ActionTool) bool {
		return t.Name == name && slices.ContainsFunc(t.Actions, func(a ToolAction) bool {
			return in.Action == "help" || a.Name == in.Action && a.Reads
		})
	})
}

// ownToolName is the tool's name, and whether it is one of this server's.
func (ps *WorkspaceServer) ownToolName(toolName string) (string, bool) {
	rest, mcpTool := strings.CutPrefix(toolName, "mcp__")
	server, name, named := strings.Cut(rest, "__")
	own := []string{"agentrq", "agentrq-workspace", "agentrq-" + monoflake.ID(ps.workspaceID).String()}
	return name, mcpTool && named && slices.Contains(own, server)
}

// refuseArchived has the server refuse a call made in an archived workspace.
// The caller has the call's lock.
func (ps *WorkspaceServer) refuseArchived(ctx context.Context, call *permissionCall) {
	call.answer, call.refused = entity.PermissionVerdict{Behavior: "deny"}, true
	taskID, _ := ps.cardPlace(call)
	chat := ""
	if taskID != 0 {
		chat = monoflake.ID(taskID).String()
	}
	// A native link gets the no alone: words would start it another turn.
	session, _ := ps.waitsOn(call)
	if _, link := ps.agentLink(session); !link {
		ps.notifySession(ctx, session, "notifications/claude/channel", map[string]any{
			"content": archivedRefusalText(call.p.ToolName),
			"meta":    map[string]string{"chat_id": chat, "message_id": chat, "user": "agentrq", "ts": time.Now().Format(time.RFC3339)},
		})
	}
	_ = ps.giveAnswer(ctx, call)
}

// askCall puts a call that has no card yet to the rules, the task's allow-all or
// the person, and reports whether a person was asked. An error says that nobody
// could be: see refuseUnasked. The caller has its lock.
func (ps *WorkspaceServer) askCall(ctx context.Context, call *permissionCall, client clientIdentity) (bool, error) {
	p := call.p
	taskID, cardID := ps.cardPlace(call)
	if cardID != 0 {
		return false, nil // asked already
	}
	// Before any rule or allow-all: an archived workspace allows only reading.
	if ps.writable(ctx) != nil {
		ps.answerArchived(ctx, call)
		return false, nil
	}
	sessionID, _ := ps.waitsOn(call)
	if taskID == 0 {
		var err error
		// Before any rule: nothing is allowed by a lookup that failed.
		if taskID, err = ps.guessTask(ctx, sessionID); err != nil {
			return false, err
		}
		taskID = ps.givenInstead(ctx, sessionID, p, taskID)
		ps.placeCall(call, taskID, 0)
	}
	// One that closing its task refused, asked again after a restart.
	if cardID = ps.refusedCard(ctx, taskID, p); cardID != 0 {
		ps.placeCall(call, taskID, cardID)
		ps.refuseCall(ctx, call)
		return false, nil
	}
	if taskID != 0 {
		// Before any rule: a task that cannot be read may have been closed.
		if _, err := ps.taskRow(ctx, taskID); err != nil && !errors.Is(err, entity.ErrNotFound) {
			return false, err
		}
	}
	// Before any rule or allow-all. This server's own tools stay as they are:
	// refused, an agent could not take up its next task.
	session, _ := ps.waitsOn(call)
	closing, status := ps.takenBy(ctx, taskID)
	if closing > 0 && !ps.ownTool(session, p) {
		ps.placeCall(call, taskID, 0)
		ps.refuseTaken(ctx, call, taskID, status)
		return false, nil
	}
	// A closed account's calls wait on its person: nothing allows them by itself.
	if closing >= 0 && !ps.AccountClosed() && ps.autoAllows(p.AutoAllowName(), p.InputPreview) {
		ps.allowUnasked(ctx, call, taskID, client)
		return false, nil
	}
	if taskID == 0 {
		return false, errNoTask
	}
	task, err := ps.getTask(ctx, taskID)
	if err != nil && !errors.Is(err, entity.ErrNotFound) {
		return false, err
	}
	if err == nil {
		if cardID = openCard(task, p); cardID != 0 { // from before a restart
			ps.placeCall(call, taskID, cardID)
		}
		if closing >= 0 && ps.allowsAllCall(ctx, call, task) && !waitedForHuman(task, p.RequestID) {
			ps.allowUnasked(ctx, call, taskID, client)
			return false, nil
		}
	}
	zlog.Info().Str("request_id", p.RequestID).Int64("task_id", taskID).Str("session_id", svclog.Mark(sessionID)).Msg("relaying permission request")
	if call.row == 0 {
		call.row = ps.persistToolCall(ctx, taskID, p, "pending")
	}
	posted := cardID == 0
	var postErr error
	if posted {
		asked := map[string]any{
			"type":         messageTypePermission,
			"requestId":    p.RequestID,
			"toolName":     p.ToolName,
			"description":  p.Description,
			"inputPreview": p.InputPreview,
			"status":       "pending",
		}
		if call.row != 0 { // which recorded call this asks about
			asked["toolCallId"] = monoflake.ID(call.row).String()
		}
		cardID, postErr = ps.reply(ctx, monoflake.ID(taskID).String(), permissionRequestMessageText(p.ToolName, p.Description), nil, asked)
		ps.placeCall(call, taskID, cardID)
	}
	// Closed on another server since it was read: that close found no card.
	if closing, status := ps.takenBy(ctx, taskID); closing > 0 && !ps.ownTool(session, p) {
		if cardID != 0 {
			_ = ps.patchMessage(ctx, taskID, cardID, map[string]any{"status": "cancelled", "taskClosed": status})
		}
		ps.refuseTaken(ctx, call, taskID, status)
		return false, nil
	}
	// Its task may have closed or moved as the card was posted, or found: that
	// found no request waiting on the card.
	row, err := ps.taskRow(ctx, taskID)
	if cardID == 0 && errors.Is(err, entity.ErrNotFound) {
		// The task left before the card: nobody was asked, and nobody will be.
		call.stopped = true
		ps.refuseCall(ctx, call)
		return false, nil
	}
	if postErr != nil {
		return false, postErr // no card: nobody was asked
	}
	if err == nil && isClosed(row) || errors.Is(err, entity.ErrNotFound) {
		if closed, settled := ps.settleFromCard(ctx, call); settled {
			if closed == taskMovedAway { // the move's write did not see this card
				ps.closedAtWrite(ctx, taskID, cardID, map[string]any{"status": "cancelled", "taskClosed": closed})
			}
			return false, nil
		}
	}
	if posted {
		// The agent went on to something new. A native one's cards close with its turn.
		ps.closeLeftCards(ctx, taskID, func(_ entity.Message, c cardMetadata) bool { return !nativeRequest(c.RequestID) }, nil)
	}
	return true, nil
}

// refusedCard is the card of p that closing its task refused, 0 for none, and
// for a task that is open again.
func (ps *WorkspaceServer) refusedCard(ctx context.Context, taskID int64, p agentlink.PermissionRequest) int64 {
	if taskID == 0 {
		return 0
	}
	// The row first: an open task's thread is not read for this.
	if row, err := ps.taskRow(ctx, taskID); err != nil || !isClosed(row) {
		return 0
	}
	t, err := ps.getTask(ctx, taskID)
	if err != nil {
		return 0
	}
	for _, m := range slices.Backward(oldestFirst(t)) {
		if c := cardOf(m); c.Type == messageTypePermission && c.RequestID == p.RequestID && c.asksFor(p) {
			if c.closedByTask() {
				return m.ID
			}
			break
		}
	}
	return 0
}

// openCard is the newest card of a task that still waits for an answer to p.
func openCard(t entity.Task, p agentlink.PermissionRequest) int64 {
	for _, m := range slices.Backward(oldestFirst(t)) {
		if c := cardOf(m); c.Type == messageTypePermission && c.RequestID == p.RequestID && c.Status == "pending" && c.asksFor(p) {
			return m.ID
		}
	}
	return 0
}

// autoAllowDelay gives a session time to stabilize before it is answered.
const autoAllowDelay = 100 * time.Millisecond

// allowUnasked allows a call by a rule or by its task's allow-all, and tells its
// agent a moment later. The caller has its lock.
func (ps *WorkspaceServer) allowUnasked(ctx context.Context, call *permissionCall, taskID int64, client clientIdentity) {
	zlog.Info().Str("request_id", call.p.RequestID).Str("tool", call.p.ToolName).Int64("task_id", taskID).Msg("auto-allowing permission request")
	call.answer, call.answeredAt = entity.PermissionVerdict{Behavior: "allow"}, time.Now()
	if taskID != 0 {
		call.row = ps.persistToolCall(ctx, taskID, call.p, "auto_allowed")
		var err error
		if call.closings, err = ps.closingsOf(ctx, taskID, time.Time{}); err != nil {
			call.closings = -1 // as many as it never has: nobody can say that it is open
		}
		// Read after the count: a close since then changes it, and the allow is
		// not given.
		session, _ := ps.waitsOn(call)
		switch closing, status := ps.takenBy(ctx, taskID); {
		case closing > 0 && !ps.ownTool(session, call.p):
			ps.refuseTaken(ctx, call, taskID, status)
			return
		case closing < 0:
			call.closings = -1
		}
	}
	ps.emitTelemetry(context.Background(), ActionMCPNotification, "permission_auto_allow", client)
	go func() {
		defer recovery.Log("mcp: automatic verdict")
		time.Sleep(autoAllowDelay)
		call.lock(nil)
		defer call.unlock()
		if call.end == callOpen {
			_ = ps.giveKept(context.Background(), call)
		}
	}()
}

// giveKept is giveAnswer for an answer that nobody is there to give again: one
// that could not be saved is given a little later. The caller has its lock.
func (ps *WorkspaceServer) giveKept(ctx context.Context, call *permissionCall) error {
	err := ps.giveAnswer(ctx, call)
	if !errors.Is(err, errAnswerNotSaved) {
		return err
	}
	answer := call.answer
	ps.tryAgain("mcp: giving an answer again", func() bool { return !ps.unsavedStill(call, answer) })
	return err
}

// unsavedStill gives a call's answer again, unless it has another by now, and
// reports whether that could not be saved either. A server closed or let go
// gives nothing: an allow would reach the agent after the interruption.
func (ps *WorkspaceServer) unsavedStill(call *permissionCall, answer entity.PermissionVerdict) bool {
	call.lock(nil)
	defer call.unlock()
	select {
	case <-ps.done:
		return false
	default:
	}
	if call.end != callOpen || call.answer != answer {
		return false
	}
	return errors.Is(ps.giveAnswer(context.Background(), call), errAnswerNotSaved)
}

// giveAnswer hands a call's answer to its agent, says so on the card and ends
// the call. ErrVerdictHeld when the agent is not reachable: the call then keeps
// the answer for the connection that asks again. The caller has its lock.
func (ps *WorkspaceServer) giveAnswer(ctx context.Context, call *permissionCall) error {
	behavior, said := verdictFor(call.answer.Behavior), call.marked
	call.unsaved = false
	had, asks, ok := ps.hand(ctx, call, behavior, "")
	if !ok && ps.replaced(call) {
		return errAnswered(call)
	}
	taskID, _ := ps.cardPlace(call)
	// A turn on its way to another connection, maybe on another server, reads
	// the answer off the card. Without cluster mode it may be running on a
	// server that never does, so the card stays as it is.
	held := false
	if !ok && !call.unsaved && ps.routed && nativeRequest(call.p.RequestID) {
		var err error
		if held, err = ps.turnMoves(ctx, taskID); err != nil {
			if !said {
				ps.takeBack(ctx, call)
			}
			return errAnswerNotSaved // kept here alone, the next server would never have it
		}
	}
	if held {
		if call.lost, held = ps.sayAnswer(ctx, call, true); !held {
			return errAnswerNotSaved
		}
	}
	if !ok && !held {
		if call.unsaved {
			return errAnswerNotSaved
		}
		if !said { // else a connection it left has it
			ps.takeBack(ctx, call)
		}
		zlog.Warn().Str("request_id", call.p.RequestID).Str("behavior", behavior).
			Msg("permission verdict could not be delivered; holding it for the agent's next connection")
		return ErrVerdictHeld
	}
	if call.lost != "" && call.row != 0 {
		ps.markRow(ctx, call.row, call.refusedRow())
	}
	for !ps.endIfAnswered(call, asks) {
		// Asked again as the connection it left took the answer.
		if had, asks, ok = ps.hand(ctx, call, verdictFor(call.answer.Behavior), had); !ok {
			break // kept for that connection's stream to open
		}
	}
	if call.lost != "" {
		return errTaskClosed(call.lost)
	}
	return nil
}

// sayAnswer has a call's card say its answer, and who gave it, before the agent
// is told: the write is refused once closing the task closed the card, so of an
// answer and a close at the same moment one is first, for everybody. lost is
// then what became of the task, and the answer is a no. held marks an answer
// whose agent is yet to have it. An allow that could not be saved is not to be
// given.
func (ps *WorkspaceServer) sayAnswer(ctx context.Context, call *permissionCall, held bool) (lost string, saved bool) {
	call.unsaved = false
	taskID, cardID := ps.cardPlace(call)
	if permits(call.answer.Behavior) {
		archived, err := ps.archivedSince(ctx, call, call.answeredAt)
		// A close on another server, while its card was on the way up and the
		// read after it failed, marked nothing: asked once more as it is given.
		var closing int64
		var closedAs string
		if session, _ := ps.waitsOn(call); err == nil && !archived && !ps.ownTool(session, call.p) {
			if closing, closedAs = ps.takenBy(ctx, taskID); closing < 0 {
				err = errTakenUnread
			}
		}
		if err != nil && cardID != 0 {
			call.unsaved = true
			return "", false
		}
		if err != nil {
			lost = taskUnread
		} else if archived {
			lost = taskArchived
		} else if closing > 0 {
			lost = closedAs
		}
		if lost != "" {
			call.answer = entity.PermissionVerdict{Behavior: "deny"}
		}
	}
	allows := permits(call.answer.Behavior)
	if cardID == 0 {
		if !allows || taskID == 0 {
			return lost, true
		}
		// Asked by nobody: how often its task was closed says whether it was
		// since a rule allowed it.
		n, err := ps.closingsOf(ctx, taskID, time.Time{})
		if err == nil {
			_, err = ps.taskRow(ctx, taskID) // a move is no close: its task is not found here
		}
		switch {
		case errors.Is(err, entity.ErrNotFound):
			lost, call.stopped = taskMovedAway, true
		case err != nil:
			lost = taskUnread
		case n != call.closings:
			lost = taskClosedSince
		default:
			return "", true
		}
		call.answer = entity.PermissionVerdict{Behavior: "deny"}
		return lost, true
	}
	if ps.updateMessageMetadata == nil || call.stopped {
		return lost, true
	}
	update := map[string]any{"status": call.answer.Behavior}
	if call.marked || len(call.tried) > 0 { // with an answer before this one
		maps.Copy(update, byNobody)
	}
	if !call.answeredAt.IsZero() {
		update[messageMetadataAnswered] = call.answeredAt
	}
	if lost != "" {
		update[messageMetadataClosed] = lost
	}
	// The server's own no is not stored as a person's.
	if call.refused {
		update["status"] = "cancelled"
	}
	if held && lost == "" { // nobody takes the mark off one refused already
		update[messageMetadataHeld] = true
	}
	if call.answer.DecidedBy != "" { // absent says that the user decided
		update["decidedBy"] = call.answer.DecidedBy
	}
	if call.answer.SlackUserID != "" {
		update["decided_in_slack"] = true
		update["slack_user_id"] = call.answer.SlackUserID
		update["slack_user_name"] = call.answer.SlackUserName
	}
	err := ps.patchMessage(entity.WithAnswer(ctx, call.answer.PersonID), taskID, cardID, update)
	var closed *entity.TaskClosedError
	switch {
	case err == nil:
		call.marked, call.tried = true, nil
		return lost, true
	case !allows && len(call.tried) == 0:
		return lost, true // a no needs nobody's leave, but over an allow the card may say
	case errors.As(err, &closed):
		lost = closed.Status
	case errors.Is(err, entity.ErrNotFound):
		lost = "deleted"
	default:
		call.unsaved, call.tried = true, append(call.tried, call.answeredAt)
		return "", false
	}
	call.answer, call.stopped = entity.PermissionVerdict{Behavior: "deny"}, lost == taskMovedAway
	return lost, true
}

// unsavedAnswer is whether a card that says an answer given at at says one that
// nobody has.
func (c *permissionCall) unsavedAnswer(at time.Time) bool {
	return slices.ContainsFunc(c.tried, at.Equal)
}

// byNobody takes who answered off a card.
var byNobody = map[string]any{"decidedBy": nil, "decided_in_slack": nil, "slack_user_id": nil, "slack_user_name": nil}

// takeBack has a card wait again for an answer that no connection took.
func (ps *WorkspaceServer) takeBack(ctx context.Context, call *permissionCall) {
	if !call.marked {
		return
	}
	call.marked = false
	if !ps.waitsAgain(ctx, call) {
		call.tried = append(call.tried, call.answeredAt)
		ps.takeBackLater(call)
	}
}

// waitsAgain writes a call's card as waiting, and is false for a write to try
// again. One that its task closed stays so.
func (ps *WorkspaceServer) waitsAgain(ctx context.Context, call *permissionCall) bool {
	taskID, cardID := ps.cardPlace(call)
	update := map[string]any{"status": "pending", messageMetadataHeld: nil, messageMetadataAnswered: nil}
	maps.Copy(update, byNobody)
	return written(ps.patchMessage(ctx, taskID, cardID, update))
}

// takeBackLater has the card of a call wait again once the database can be
// reached, if it says the answer tried: else nobody can press its buttons, and
// its agent waits. An answer given meanwhile ends it.
func (ps *WorkspaceServer) takeBackLater(call *permissionCall) {
	ps.tryAgain("mcp: taking an answer back", func() bool {
		call.lock(nil)
		defer call.unlock()
		if call.end != callOpen || len(call.tried) == 0 {
			return true
		}
		taskID, cardID := ps.cardPlace(call)
		t, err := ps.getTask(context.Background(), taskID)
		if err != nil && !errors.Is(err, entity.ErrNotFound) {
			return false
		}
		i := slices.IndexFunc(t.Messages, func(m entity.Message) bool { return m.ID == cardID })
		if i >= 0 && call.unsavedAnswer(cardOf(t.Messages[i]).AnsweredAt) && !ps.waitsAgain(context.Background(), call) {
			return false
		}
		call.tried = nil
		return true
	})
}

// hand gives an answer to the connection waiting for it, or to the one the call
// moves to as that fails: which has it now, and at which asking. had is the one
// that has it already.
func (ps *WorkspaceServer) hand(ctx context.Context, call *permissionCall, behavior, had string) (session string, asks int, ok bool) {
	native := nativeRequest(call.p.RequestID)
	for {
		session, asks = ps.waitsOn(call)
		if ps.replaced(call) {
			return "", asks, false
		}
		// Each asking of a native agent is a question of its own that needs an
		// answer; an MCP agent's goes by the id, and it has that one.
		if session == had && had != "" && !native {
			return session, asks, true
		}
		if ps.tellVerdict(ctx, session, call, behavior) || session == had && had != "" {
			return session, asks, true
		}
		if _, now := ps.waitsOn(call); now == asks {
			return "", asks, false
		}
	}
}

// answerCall answers a call and tells its agent.
func (ps *WorkspaceServer) answerCall(ctx context.Context, call *permissionCall, v entity.PermissionVerdict, origin verdictOrigin) error {
	call.lock(nil)
	defer call.unlock()
	if call.end != callOpen || ps.replaced(call) {
		return errAnswered(call)
	}
	// Neither a person nor allow-all approves in an archived workspace.
	if v.Behavior != "deny" && ps.writable(ctx) != nil {
		return ErrArchivedAnswer
	}
	if closed, settled := ps.settleFromCard(ctx, call); settled {
		if closed != "" {
			return errTaskClosed(closed)
		}
		return errAnswered(call)
	}
	// An answer the agent has not got yet stands: neither allow-all nor an
	// extension may turn a person's deny into an allow.
	if call.answer.Behavior != "" && origin != verdictFromHuman {
		return fmt.Errorf("request already answered: %s", call.p.RequestID)
	}
	v.PersonID = 0 // allow-all is nobody's answer
	if origin != verdictAutomatic {
		v.PersonID = entity.GetPerson(ctx)
	}
	call.answer, call.answeredAt = v, time.Now()
	behavior := verdictFor(v.Behavior)
	ps.countVerdict(ctx, behavior, origin)
	if call.row != 0 {
		status := "denied"
		if behavior == "allow" {
			status = "allowed"
		}
		ps.markRow(ctx, call.row, status)
	}
	// Its task may have closed as that was written, and an allow counts only
	// while it is open.
	if behavior == "allow" {
		if closed, settled := ps.settleFromCard(ctx, call); settled && closed != "" {
			return errTaskClosed(closed)
		} else if settled {
			return errAnswered(call)
		}
	}
	if origin == verdictAutomatic {
		return ps.giveKept(ctx, call)
	}
	err := ps.giveAnswer(ctx, call)
	if errors.Is(err, errAnswerNotSaved) {
		call.answer = entity.PermissionVerdict{} // the person may answer again
		if len(call.tried) > 0 {
			ps.takeBackLater(call)
		}
		if call.row != 0 {
			ps.markRow(ctx, call.row, "pending")
		}
	}
	if err == nil || errors.Is(err, ErrVerdictHeld) {
		ps.allowAlways(ctx, call)
	}
	return err
}

// markRow moves a call's tool_calls row on.
func (ps *WorkspaceServer) markRow(ctx context.Context, row int64, status string) {
	if ps.updateToolCallStatus == nil {
		return
	}
	// Not found: the task was deleted, and its tool calls with it.
	if err := ps.updateToolCallStatus(ctx, row, status, ""); err != nil && !errors.Is(err, entity.ErrNotFound) {
		zlog.Error().Err(err).Int64("tool_call_id", row).Str("status", status).Msg("failed to update tool call status")
	}
}

// countVerdict reports a decision, once and under who made it. An automatic one
// is reported where it is decided.
//
// No inbound MCP request is available here, so client identity is unknown.
func (ps *WorkspaceServer) countVerdict(ctx context.Context, behavior string, origin verdictOrigin) {
	by := map[verdictOrigin]string{verdictFromHuman: "permission_manual_", verdictFromExtension: "permission_extension_"}[origin]
	if by != "" && (behavior == "allow" || behavior == "deny") {
		ps.emitTelemetry(ctx, ActionMCPNotification, by+behavior, clientIdentity{})
	}
}

// allowAlways saves the rule that a person's "allow always" for a call makes,
// once the answer is taken: one refused, or not saved, makes none.
func (ps *WorkspaceServer) allowAlways(ctx context.Context, call *permissionCall) {
	tool := call.p.AutoAllowName()
	if call.answer.Behavior != "allow_always" || call.ruled || tool == "" || ps.allowTool == nil {
		return
	}
	taskID, _ := ps.cardPlace(call)
	// None for a task taken from its agent, or one that cannot be read: an
	// answer held for the agent has had no such check.
	if closing, _ := ps.takenBy(ctx, taskID); closing != 0 {
		return
	}
	call.ruled = true
	rule := ps.buildAutoAllowRule(tool, &call.p)
	ps.autoAllowedToolsMu.Lock()
	defer ps.autoAllowedToolsMu.Unlock()
	if rule == "" || slices.Contains(ps.autoAllowedTools, rule) {
		return
	}
	// The list as stored: a rule removed since this one was read is not added
	// back, and one that could not be stored is asked about again.
	stored, err := ps.allowTool(ctx, rule)
	if err != nil {
		zlog.Error().Err(err).Int64("workspace_id", ps.workspaceID).Int64("task_id", taskID).Str("tool", tool).Msg("auto-allow rule not saved")
		return
	}
	ps.autoAllowedTools = stored
	ps.audited(ctx, audit.WorkspaceAutoAllowedToolsUpdate, taskID).Str("permission_request_id", call.p.RequestID).Str("tool", tool).
		Msg("tool allowed always")
}

// settleFromCard reads a call's card for what became of it elsewhere, and
// reports whether no answer may be given any more: what this server still holds,
// an answer included, is then out of date. A card that another server answered
// or closed ends the call. One that closing its task refused, or whose task was
// deleted, has its agent told no, and closed says what became of the task. The
// caller has the call's lock.
func (ps *WorkspaceServer) settleFromCard(ctx context.Context, call *permissionCall) (closed string, settled bool) {
	taskID, cardID := ps.cardPlace(call)
	if call.end != callOpen || cardID == 0 || call.marked {
		return "", false
	}
	t, err := ps.getTask(ctx, taskID)
	if errors.Is(err, entity.ErrNotFound) {
		// Not found here is a moved task, whose card can still be written, or
		// one deleted, perhaps on another server, unheard here.
		if errors.Is(ps.patchMessage(ctx, taskID, cardID, map[string]any{}), entity.ErrNotFound) {
			ps.refuseCall(ctx, call)
			return "deleted", true
		}
		call.stopped = true
		ps.refuseCall(ctx, call)
		return taskMovedAway, true
	}
	if err != nil {
		return "", false // not readable: what is held here is all there is
	}
	i := slices.IndexFunc(t.Messages, func(m entity.Message) bool { return m.ID == cardID })
	if i < 0 {
		return "", false
	}
	c := cardOf(t.Messages[i])
	if c.closedByTask() {
		call.stopped = c.stopped()
		ps.refuseCall(ctx, call)
		return c.TaskClosed, true
	}
	if c.Status == "" || c.Status == "pending" || call.unsavedAnswer(c.AnsweredAt) {
		return "", false // waiting, or with an answer from here that nobody has
	}
	ps.endCall(call, callClosed)
	return "", true
}

// refuseCall answers a call with no, as its task was closed, moved or deleted:
// never an allow, not even one given before and yet to be delivered. An agent
// that is not reachable is told when it asks again. The caller has the call's
// lock.
func (ps *WorkspaceServer) refuseCall(ctx context.Context, call *permissionCall) {
	call.answer, call.refused = entity.PermissionVerdict{Behavior: "deny"}, false
	if call.row != 0 {
		ps.markRow(ctx, call.row, call.refusedRow())
	}
	_ = ps.giveAnswer(ctx, call)
}

// refusedRow is what the tool call row of a refused call says, as its card.
func (c *permissionCall) refusedRow() string {
	if c.stopped {
		return "cancelled"
	}
	return "denied"
}

// refuseIfOpen is refuseCall for a call the caller does not hold.
func (ps *WorkspaceServer) refuseIfOpen(ctx context.Context, call *permissionCall, stopped bool) {
	call.lock(nil)
	defer call.unlock()
	if call.end == callOpen {
		// One a move stopped stays so, whatever refuses it again.
		call.stopped = call.stopped || stopped
		ps.refuseCall(ctx, call)
	}
}

// closeCall ends a call nobody answers any more: its card and its row say
// cancelled, and an answer kept for its agent goes with it. It waits for a
// delivery under way.
func (ps *WorkspaceServer) closeCall(ctx context.Context, call *permissionCall) {
	call.lock(nil)
	defer call.unlock()
	ps.forgetVerdicts(func(v *unheardVerdict) bool { return v.void && v.call == call })
	if call.end != callOpen {
		return
	}
	if taskID, cardID := ps.cardPlace(call); cardID != 0 && ps.updateMessageMetadata != nil {
		update := map[string]any{"status": "cancelled"}
		if call.marked { // with an answer that was not sent: no server is to tell it
			update[messageMetadataHeld], update[messageMetadataAnswered] = nil, nil
			maps.Copy(update, byNobody)
		}
		_ = ps.patchMessage(ctx, taskID, cardID, update)
	}
	if call.row != 0 {
		ps.markRow(ctx, call.row, "cancelled")
	}
	ps.endCall(call, callClosed)
}

// recheckAllowAll answers a call that waits, when allow-all is on for its task
// by now.
func (ps *WorkspaceServer) recheckAllowAll(ctx context.Context, call *permissionCall) {
	taskID, _ := ps.cardPlace(call)
	if taskID == 0 {
		return // nobody was asked
	}
	t, err := ps.getTask(ctx, taskID)
	if err != nil || waitedForHuman(t, call.p.RequestID) || !ps.allowsAllCall(ctx, call, t) {
		return
	}
	// Allow all does not outlast the task: none of it for one taken, or one
	// that cannot be said not to be.
	if closing, _ := ps.takenBy(ctx, taskID); closing != 0 {
		return
	}
	if ps.answerCall(ctx, call, entity.PermissionVerdict{Behavior: "allow"}, verdictAutomatic) == nil {
		ps.emitTelemetry(ctx, ActionMCPNotification, "permission_auto_allow", clientIdentity{})
	}
}

// allowsAllCall is allowsAll for a call already filed.
func (ps *WorkspaceServer) allowsAllCall(ctx context.Context, call *permissionCall, t entity.Task) bool {
	session, _ := ps.waitsOn(call)
	ps.callsMu.Lock()
	wasOn := slices.Clone(call.wasOn)
	ps.callsMu.Unlock()
	return ps.allowsAll(ctx, session, call.p, t, call.askedAt(t), wasOn...)
}

// RecheckRequests is recheckAllowAll for every call that names no task: a change
// of any task may have ended the doubt over which one it is for.
func (ps *WorkspaceServer) RecheckRequests(ctx context.Context) {
	for _, call := range ps.callsWhere(func(c *permissionCall) bool { return c.p.TaskID == "" }) {
		ps.recheckAllowAll(ctx, call)
	}
}

// streamOpened settles what waited for a session's push stream: the answers
// kept for it, since after a restart or a dropped connection its client keeps
// its session id and never asks again; and the calls it made before the stream
// was back, when its agent was not known yet and so no allow-all could answer.
func (ps *WorkspaceServer) streamOpened(stream context.Context, sessID string) {
	if !ps.takeOverLost(stream, sessID) {
		return
	}
	// An answer is settled whole even when the stream drops again: cut between
	// telling the agent and closing the card, the card would stay open for good.
	ctx := context.WithoutCancel(stream)
	ps.tellUnheard(ctx, sessID)
	ps.tellLeft(ctx)
	var waiting []*permissionCall
	for _, call := range ps.callsWhere(func(c *permissionCall) bool { return c.session == sessID }) {
		// An answer under way may have missed the stream. Not waited for once the
		// stream is gone: the client's next one settles it.
		if !call.lock(stream.Done()) {
			return
		}
		if ps.settleKept(ctx, call) {
			waiting = append(waiting, call)
		}
	}
	for _, call := range waiting {
		ps.recheckAllowAll(ctx, call)
	}
}

// giveHeld gives what was kept back while the account was closed, to the
// sessions whose push stream stayed open through it.
func (ps *WorkspaceServer) giveHeld(ctx context.Context) {
	ps.confirmingMu.Lock()
	var sessions []string
	for _, v := range ps.unheard {
		sessions = append(sessions, v.sessID)
	}
	ps.confirmingMu.Unlock()
	for _, sessID := range sessions {
		ps.tellUnheard(ctx, sessID)
	}
	for _, call := range ps.callsWhere(func(c *permissionCall) bool { return c.session != "" }) {
		call.lock(nil)
		ps.settleKept(ctx, call)
	}
}

// settleKept gives a call the answer kept for it, unlocks it, and reports
// whether it still waits for one. The caller has its lock.
func (ps *WorkspaceServer) settleKept(ctx context.Context, call *permissionCall) (waits bool) {
	defer call.unlock()
	if call.end != callOpen {
		return false
	}
	if _, settled := ps.settleFromCard(ctx, call); settled {
		return false
	}
	if call.answer.Behavior != "" {
		_ = ps.giveKept(ctx, call)
		return false
	}
	return true
}

// ErrAnswerOnCard refuses an answer that names only a request id its task has
// more than one card for. It is shown to the person as it is.
const ErrAnswerOnCard entity.AnswerRefusal = "This task has more than one request with this id, so your answer was not used. Open the task in AgentRQ, reload the page and answer on the card there."

// ErrTaskGone refuses an answer to a request of a task that was moved or
// deleted, which stopped it. It is shown to the person as it is.
const ErrTaskGone entity.AnswerRefusal = "This request was stopped because its task was moved or deleted, so your answer was not used."

// ErrQuestionLeft refuses an answer to a question whose agent waits on it no
// longer, and which is closed by that answer.
const ErrQuestionLeft entity.AnswerRefusal = "The agent stopped waiting for this answer, so the question is closed now. The agent must ask again."

// ErrNotHeld refuses an answer to a waiting request that this server does not
// hold, outside cluster mode: another server may, so its card is left as it
// is. It is shown to the person as it is.
const ErrNotHeld entity.AnswerRefusal = "Your answer did not reach the agent: try again where it is connected, or ask it again."

// ErrAnsweredBefore refuses an answer to a question that has one, or that a
// Stop ended a moment before.
const ErrAnsweredBefore entity.AnswerRefusal = "This question was already answered or closed, so this answer was not used."

// taskMovedAway is what a card says closed it when its task was moved.
const taskMovedAway = entity.TakenMoved

// errTaskClosed refuses an answer to a request that closing its task, to
// status, or moving it, already refused. It is shown to the person as it is.
func errTaskClosed(status string) error {
	if status == taskMovedAway {
		return ErrTaskGone
	}
	return entity.AnswerRefusal("This request was refused because its task was " + status + ", so your answer was not used.")
}

// closedBy is the status that closing the task of v's card refused it with, ""
// for a card that was not.
func (ps *WorkspaceServer) closedBy(ctx context.Context, v entity.PermissionVerdict) string {
	if v.TaskID == 0 {
		return ""
	}
	t, err := ps.getTask(ctx, v.TaskID)
	if err != nil {
		return ""
	}
	for _, m := range slices.Backward(oldestFirst(t)) {
		if c := cardOf(m); c.Type == messageTypePermission && (m.ID == v.CardID || v.CardID == 0 && c.RequestID == v.RequestID) {
			if c.closedByTask() {
				return c.TaskClosed
			}
			break
		}
	}
	return ""
}

// taskClosedSince is what became of a task that was closed since a rule allowed
// a command, open again or not.
const taskClosedSince = "closed"

// errTakenUnread is takenBy's failure, for an answer that waits on it.
const errTakenUnread err = "could not read whether the task was taken from its agent"

// errAnswerNotSaved refuses an answer that could not be written on its card.
const errAnswerNotSaved = entity.ErrAnswerNotSaved

// errNobodyWaits refuses an answer to a request no agent waits on here.
const errNobodyWaits err = "unknown request ID (expired)"

func errExpired(v entity.PermissionVerdict) error {
	return fmt.Errorf("%w: %s", errNobodyWaits, v.RequestID)
}

// notHeld is the refusal of an answer this server has no request for, outside
// cluster mode: ErrNotHeld while the card still waits, nil for one that does
// not.
func (ps *WorkspaceServer) notHeld(ctx context.Context, v entity.PermissionVerdict) error {
	if v.TaskID == 0 {
		return nil
	}
	t, err := ps.getTask(ctx, v.TaskID)
	if err != nil {
		return fmt.Errorf("could not read the card of a verdict: %w", err)
	}
	for _, m := range slices.Backward(oldestFirst(t)) {
		if c := cardOf(m); c.Type == messageTypePermission && (m.ID == v.CardID || v.CardID == 0 && c.RequestID == v.RequestID) {
			if c.Status == "pending" {
				return ErrNotHeld
			}
			break
		}
	}
	return nil
}

// closeAnsweredCard closes the card a refused answer was for: nobody waits on
// it, and left pending it would ask the person for good. Only in cluster mode,
// where every answer reaches the server that holds the request, so an MCP agent
// may still wait: it is sent a no, after an allow with the word to ask again.
// told reports that it was, now or by an earlier word; waits, that the card is
// left pending as no agent took it.
func (ps *WorkspaceServer) closeAnsweredCard(ctx context.Context, v entity.PermissionVerdict) (told, waits bool) {
	closed := ps.closeLeftCards(ctx, v.TaskID, func(m entity.Message, c cardMetadata) bool {
		if v.CardID != 0 && m.ID != v.CardID || v.CardID == 0 && c.RequestID != v.RequestID {
			return false
		}
		if !nativeRequest(c.RequestID) {
			return true
		}
		moves, err := ps.turnMoves(ctx, v.TaskID)
		return err == nil && !moves // else whoever takes the turn over may wait on it
	}, func(own *permissionCall, c cardMetadata) bool {
		// Nothing to say to a native agent, nor under an id that another
		// request now waits under.
		if nativeRequest(c.RequestID) || len(ps.callsWhere(func(o *permissionCall) bool { return o != own && o.p.RequestID == c.RequestID })) > 0 {
			return true
		}
		t, err := ps.taskRow(ctx, v.TaskID)
		if errors.Is(err, entity.ErrNotFound) || err == nil && (t.Status != "ongoing" || t.Assignee != "agent") {
			return true
		}
		word := ""
		if permits(v.Behavior) {
			word = lostWord
		}
		told = err == nil && ps.tellAgent(ctx, t, c.RequestID, word)
		waits = !told
		return told
	})
	if told && permits(v.Behavior) {
		ps.markAskedAgain(ctx, v)
	}
	if !told && !waits && len(closed) == 0 {
		told = ps.toldToAskAgain(ctx, v)
	}
	return told, waits
}

// markAskedAgain has the card an answer was for say that its agent was told.
func (ps *WorkspaceServer) markAskedAgain(ctx context.Context, v entity.PermissionVerdict) {
	if m, ok := ps.answeredCard(ctx, v); ok {
		_ = ps.patchMessage(ctx, v.TaskID, m.ID, map[string]any{messageMetadataAskedAgain: true})
	}
}

// toldToAskAgain reports whether the card an answer was for says that its
// agent was told to ask again.
func (ps *WorkspaceServer) toldToAskAgain(ctx context.Context, v entity.PermissionVerdict) bool {
	m, ok := ps.answeredCard(ctx, v)
	return ok && cardOf(m).AskedAgain
}

// answeredCard is the newest card an answer may be for.
func (ps *WorkspaceServer) answeredCard(ctx context.Context, v entity.PermissionVerdict) (entity.Message, bool) {
	if v.TaskID == 0 {
		return entity.Message{}, false
	}
	t, err := ps.getTask(ctx, v.TaskID)
	if err != nil {
		return entity.Message{}, false
	}
	for _, m := range slices.Backward(oldestFirst(t)) {
		if c := cardOf(m); c.Type == messageTypePermission && (m.ID == v.CardID || v.CardID == 0 && c.RequestID == v.RequestID) {
			return m, true
		}
	}
	return entity.Message{}, false
}

// closeLeftCards closes the pending cards of a task that which picks and no
// call waits on, a restart having forgotten their calls, and returns the
// request ids of those it closed. tell, if any, is asked before each closes:
// false leaves it pending.
func (ps *WorkspaceServer) closeLeftCards(ctx context.Context, taskID int64, which func(entity.Message, cardMetadata) bool, tell func(*permissionCall, cardMetadata) bool) (closed []string) {
	if taskID == 0 || ps.updateMessageMetadata == nil {
		return nil
	}
	t, err := ps.getTask(ctx, taskID)
	if err != nil {
		zlog.Warn().Err(err).Int64("task_id", taskID).Msg("could not read the permission cards left open")
		return nil
	}
	for _, m := range oldestFirst(t) {
		if c := cardOf(m); c.Type == messageTypePermission && c.Status == "pending" && which(m, c) && ps.closeLeftCard(ctx, taskID, m.ID, tell) {
			closed = append(closed, c.RequestID)
		}
	}
	return closed
}

// closeLeftCard files the card's call while it closes it, so an agent asking
// again meanwhile waits, and then asks anew. It never waits for another call:
// its caller may hold one.
func (ps *WorkspaceServer) closeLeftCard(ctx context.Context, taskID, cardID int64, tell func(*permissionCall, cardMetadata) bool) (closed bool) {
	if ps.cardHeld != nil && ps.cardHeld(cardID) {
		return false // by this server, or by the one a moved task left
	}
	call, c, filed, _ := ps.fileCardCall(ctx, taskID, cardID)
	if !filed {
		return false
	}
	defer call.unlock()
	defer ps.endCall(call, callClosed)
	// Asked again just before, by a call that has this card, or is being asked
	// and may take it.
	again := ps.callsWhere(func(o *permissionCall) bool {
		return o != call && (o.cardID == cardID || o.cardID == 0 && len(o.busy) > 0 && o.p.RequestID == c.RequestID && c.asksFor(o.p))
	})
	if c.Status != "pending" || len(again) > 0 || tell != nil && !tell(call, c) {
		return false
	}
	err := ps.patchMessage(ctx, taskID, cardID, map[string]any{"status": "cancelled", messageMetadataExpired: true})
	ps.closeLeftRow(ctx, taskID, cardID, "pending", "cancelled")
	return err == nil
}

// closeLeftRow has the tool call row of a card closed with no call, which
// otherwise goes on saying was, say now. A card does not name its row: it is
// the last like it recorded before the card was posted.
func (ps *WorkspaceServer) closeLeftRow(ctx context.Context, taskID, cardID int64, was, now string) {
	t, err := ps.getTask(ctx, taskID)
	i := slices.IndexFunc(t.Messages, func(m entity.Message) bool { return m.ID == cardID })
	if err != nil || i < 0 {
		return
	}
	c := cardOf(t.Messages[i])
	name, input := column.Fit(c.ToolName, toolCallNameMaxLen), truncateForStorage(c.InputPreview, toolCallInputPreviewMaxLen)
	var row entity.ToolCall
	for _, r := range t.ToolCalls {
		if r.ToolName == name && r.InputPreview == input && !r.CreatedAt.After(t.Messages[i].CreatedAt) && !r.CreatedAt.Before(row.CreatedAt) {
			row = r
		}
	}
	if row.Status == was {
		ps.markRow(ctx, row.ID, now)
	}
}

func errAnswered(c *permissionCall) error {
	return fmt.Errorf("request already answered (expired): %s", c.p.RequestID)
}

// answeredCall is the open call a verdict is for: the one of the card it names.
// An older client names only the request id, which is enough while the task has
// one card with it.
func (ps *WorkspaceServer) answeredCall(ctx context.Context, v entity.PermissionVerdict) (*permissionCall, error) {
	if v.CardID == 0 {
		return ps.callByRequestID(ctx, v)
	}
	ps.awaitPosting(func(c *permissionCall) bool { return c.taskID == v.TaskID })
	if found := ps.callsWhere(func(c *permissionCall) bool { return c.cardID == v.CardID && c.taskID == v.TaskID }); len(found) > 0 {
		return found[0], nil
	}
	return ps.movingCall(ctx, v, func(m entity.Message, _ cardMetadata) bool { return m.ID == v.CardID })
}

func (ps *WorkspaceServer) callByRequestID(ctx context.Context, v entity.PermissionVerdict) (*permissionCall, error) {
	taskID := v.TaskID
	ps.awaitPosting(func(c *permissionCall) bool { return c.p.RequestID == v.RequestID })
	// One with no card was shown to nobody, so no answer is for it.
	open := ps.callsWhere(func(c *permissionCall) bool {
		return c.p.RequestID == v.RequestID && c.cardID != 0 && (taskID == 0 || c.taskID == taskID)
	})
	switch len(open) {
	case 0:
		if taskID != 0 {
			_, err := ps.taskRow(ctx, taskID)
			if errors.Is(err, entity.ErrNotFound) {
				return nil, ErrTaskGone
			}
			if err != nil {
				return nil, fmt.Errorf("could not read a verdict's task: %w", err)
			}
		}
		if !nativeRequest(v.RequestID) {
			return nil, errExpired(v)
		}
		if err := ps.oneCard(ctx, taskID, v.RequestID); err != nil {
			return nil, err
		}
		return ps.movingCall(ctx, v, func(_ entity.Message, c cardMetadata) bool { return c.RequestID == v.RequestID })
	case 1:
		taskID, _ = ps.cardPlace(open[0])
		return open[0], ps.oneCard(ctx, taskID, v.RequestID)
	}
	return nil, ErrAnswerOnCard
}

// oneCard is ErrAnswerOnCard when a task has several cards with a request id,
// answered ones too: the answer may be for one of those. An expired one whose
// call was asked anew is no other request.
func (ps *WorkspaceServer) oneCard(ctx context.Context, taskID int64, requestID string) error {
	t, err := ps.getTask(ctx, taskID)
	if errors.Is(err, entity.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("could not read the cards of a verdict's task: %w", err)
	}
	var cards, expired []cardMetadata
	for _, m := range t.Messages {
		if c := cardOf(m); c.Type == messageTypePermission && c.RequestID == requestID {
			if c.Expired {
				expired = append(expired, c)
			} else {
				cards = append(cards, c)
			}
		}
	}
	for _, e := range expired {
		if !slices.ContainsFunc(cards, func(c cardMetadata) bool {
			return c.asksFor(agentlink.PermissionRequest{ToolName: e.ToolName, Description: e.Description, InputPreview: e.InputPreview})
		}) {
			cards = append(cards, e)
		}
	}
	if len(cards) > 1 {
		return ErrAnswerOnCard
	}
	return nil
}
