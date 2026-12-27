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
	"slices"
	"strings"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
)

// A permission request nobody can be asked about is refused, or its agent waits
// for ever. When the database failed it, only that it was refused is
// remembered, and the agent is told to ask again once that can be written on
// its task. Nothing is kept to be asked, or allowed, later.

const permissionRequestMethod = "notifications/claude/channel/permission_request"

var (
	// askWaits are the waits between the tries of one request, and askTry how
	// long one try may take.
	askWaits = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second}
	askTry   = 5 * time.Second
	// tellWithin is how long a refusal is remembered, and toldFor how long its
	// command is not told of again: one that fails for more than an outage would
	// be asked and refused for ever.
	tellWithin = time.Hour
	toldFor    = time.Minute
)

// told is a call its agent has been told to ask again about.
type told struct {
	session string
	p       agentlink.PermissionRequest
	at      time.Time
}

// errNoTask is a request of an agent that has no open task to be asked on.
var errNoTask = errors.New("no task is open")

// refusal is one agent's requests on one task that were refused because the
// database did not answer.
type refusal struct {
	session string
	taskID  int64 // 0 when that could not be read either
	since   time.Time
	native  bool                          // asked over a native link
	asked   []agentlink.PermissionRequest // the row of each in ToolCallRowID
	// admit checks a sender who could not be checked; nil for one who was.
	admit func(context.Context) (bool, error)
}

// pause waits, and is false when the server goes first.
func (ps *WorkspaceServer) pause(d time.Duration) bool {
	select {
	case <-ps.done:
	case <-ps.stopping:
	case <-time.After(d):
		return true
	}
	return false
}

// askOrRefuse asks a call, trying a few times while the database does not
// answer, and then refuses it. The caller has the call's lock, which is free
// between the tries.
func (ps *WorkspaceServer) askOrRefuse(ctx context.Context, call *permissionCall, ask int, client clientIdentity) bool {
	waits := askWaits
	for {
		try, cancel := context.WithTimeout(ctx, askTry)
		asked, err := ps.askCall(try, call, client)
		cancel()
		if err == nil {
			ps.forgetRefusal(ps.sessionOf(call), call.p)
			return asked
		}
		if ctx.Err() != nil {
			return false // withdrawn, or moving: its link says which
		}
		if errors.Is(err, errNoTask) || len(waits) == 0 {
			ps.refuseUnasked(ctx, call, err)
			return false
		}
		zlog.Warn().Err(err).Str("request_id", call.p.RequestID).Msg("could not ask about a permission request; trying again")
		call.unlock()
		there := ps.pause(waits[0])
		call.lock(nil)
		waits = waits[1:]
		if _, asks := ps.waitsOn(call); !there || asks != ask || call.end != callOpen || call.answer.Behavior != "" {
			return false
		}
	}
}

func (ps *WorkspaceServer) sessionOf(call *permissionCall) string {
	session, _ := ps.waitsOn(call)
	return session
}

// refuseUnasked has the server refuse a call that nobody could be shown. The
// caller has its lock.
func (ps *WorkspaceServer) refuseUnasked(ctx context.Context, call *permissionCall, why error) {
	ctx, cancel := context.WithTimeout(ctx, askTry)
	defer cancel()
	call.answer, call.refused = entity.PermissionVerdict{Behavior: "deny"}, true
	taskID, _ := ps.cardPlace(call)
	session := ps.sessionOf(call)
	p := call.p
	p.ToolCallRowID, call.row = cmp.Or(call.row, p.ToolCallRowID), 0
	if p.ToolCallRowID != 0 {
		ps.markRow(ctx, p.ToolCallRowID, "cancelled")
	}
	switch {
	case errors.Is(why, errNoTask):
		ps.tellAgent(ctx, session, 0, "AgentRQ has no open task to ask about "+p.ToolName+
			" on, so nobody was asked. The server refused the request; no person denied it. Set a task ongoing and ask again.")
	case !ps.toldLately(session, p):
		ps.remember(&refusal{session: session, taskID: taskID, asked: []agentlink.PermissionRequest{p}})
	}
	zlog.Warn().Err(why).Str("request_id", p.RequestID).Msg("refused a permission request nobody could be asked about")
	_ = ps.giveAnswer(ctx, call)
}

// RefuseUnchecked takes the permission request of a session connected here
// whose sender cannot be checked: an agent sends it once, so one turned away is
// lost. It is asked if the check says yes within a few tries, and refused
// otherwise. False says that this was not one to take.
func (ps *WorkspaceServer) RefuseUnchecked(ctx context.Context, sessionID string, data []byte, admit func(context.Context) (bool, error)) bool {
	var msg struct {
		Method string                      `json:"method"`
		Params agentlink.PermissionRequest `json:"params"`
	}
	if json.Unmarshal(data, &msg) != nil || msg.Method != permissionRequestMethod || !ps.Connected(sessionID) {
		return false
	}
	p := msg.Params
	ctx = context.WithoutCancel(ctx)
	for _, wait := range askWaits {
		if !ps.pause(wait) {
			return true
		}
		try, cancel := context.WithTimeout(ctx, askTry)
		ok, err := admit(try)
		cancel()
		if err == nil {
			if ok {
				ps.relayPermissionRequest(ctx, sessionID, p, clientIdentity{})
			}
			return ok
		}
	}
	ps.forgetLastAnswer(sessionID, p.RequestID)
	// One asked before and still waiting on its card goes on waiting; the card
	// of another command under this id must not answer this one.
	waits := false
	ps.callsMu.Lock()
	for _, c := range ps.calls {
		if c.session != sessionID || c.p.RequestID != p.RequestID {
			continue
		}
		if c.p.SameCall(p) {
			waits = true
		} else {
			c.replacedAt = c.asks
		}
	}
	ps.callsMu.Unlock()
	if waits {
		return true
	}
	ps.notifySession(ctx, sessionID, "notifications/claude/channel/permission", map[string]any{"request_id": p.RequestID, "behavior": "deny"})
	p.ToolCallRowID = 0 // none of the sender's words
	ps.remember(&refusal{session: sessionID, taskID: ps.lastTaskOf(sessionID), asked: []agentlink.PermissionRequest{p}, admit: admit})
	return true
}

// Connected reports whether a session is one of this server's.
func (ps *WorkspaceServer) Connected(sessionID string) bool {
	return ps.mcpSession(sessionID) != nil
}

// lastTaskOf is the task a session was last known to be on, read from memory.
func (ps *WorkspaceServer) lastTaskOf(sessID string) int64 {
	ps.sessionTasksMu.RLock()
	defer ps.sessionTasksMu.RUnlock()
	if id := ps.sessionTasks[sessID]; id != 0 {
		return id
	}
	if taken := ps.sessionTaken[sessID]; len(taken) > 0 {
		return taken[len(taken)-1].id
	}
	return ps.sessionGuesses[sessID].taskID
}

// remember lists a refusal, one to a session and task, and tells the agent once
// the database answers.
func (ps *WorkspaceServer) remember(r *refusal) {
	ps.callsMu.Lock()
	defer ps.callsMu.Unlock()
	for _, o := range ps.refusals {
		if o.session == r.session && o.taskID == r.taskID {
			o.asked = append(o.asked, r.asked...)
			return
		}
	}
	r.since, r.native = time.Now(), nativeRequest(r.asked[0].RequestID)
	ps.refusals = append(ps.refusals, r)
	ps.tellLater(r)
}

func (ps *WorkspaceServer) toldLately(session string, p agentlink.PermissionRequest) bool {
	ps.callsMu.Lock()
	defer ps.callsMu.Unlock()
	ps.told = slices.DeleteFunc(ps.told, func(t told) bool { return time.Since(t.at) > toldFor })
	return slices.ContainsFunc(ps.told, func(t told) bool { return t.session == session && t.p.SameCall(p) })
}

// forgetRefusal drops the refusal of a call its session has asked again since.
func (ps *WorkspaceServer) forgetRefusal(session string, p agentlink.PermissionRequest) {
	ps.forgetRefusals(func(r *refusal) bool {
		if r.session == session {
			r.asked = slices.DeleteFunc(r.asked, p.SameCall)
		}
		return len(r.asked) == 0
	})
}

func (ps *WorkspaceServer) forgetRefusals(which func(*refusal) bool) {
	ps.callsMu.Lock()
	defer ps.callsMu.Unlock()
	ps.refusals = slices.DeleteFunc(ps.refusals, which)
}

func (ps *WorkspaceServer) remembered(r *refusal) bool {
	ps.callsMu.Lock()
	defer ps.callsMu.Unlock()
	return slices.Contains(ps.refusals, r)
}

// tellLater tries to tell of a refusal, a little later each time.
func (ps *WorkspaceServer) tellLater(r *refusal) {
	wait, within, limit := sayAgain, tellWithin, askTry
	recovery.Go("mcp: telling of a refused permission request", func() {
		most := 30 * wait
		for ps.pause(wait) && ps.remembered(r) {
			ctx, cancel := context.WithTimeout(context.Background(), limit)
			done := ps.tryTelling(ctx, r)
			cancel()
			if done || time.Since(r.since) > within {
				break
			}
			wait = min(2*wait, most)
		}
		ps.forgetRefusals(func(o *refusal) bool { return o == r })
	})
}

// tryTelling tells the agent of r once the database answers, and is true when
// there is nothing left to try: told, or no longer to be told.
func (ps *WorkspaceServer) tryTelling(ctx context.Context, r *refusal) bool {
	if r.admit != nil {
		if ok, err := r.admit(ctx); err != nil || !ok {
			return err == nil
		}
	}
	taskID := r.taskID
	if taskID == 0 {
		var err error
		if taskID, err = ps.guessTask(ctx, r.session); err != nil {
			return false
		}
	}
	var t entity.Task
	if taskID != 0 { // else an agent on no task, told on its session alone
		var err error
		if t, err = ps.getTask(ctx, taskID); err != nil {
			return errors.Is(err, entity.ErrNotFound)
		}
		closings, err := ps.closingsOf(ctx, taskID, r.since)
		if err != nil {
			return false
		}
		if closings > 0 || isClosed(t) {
			return true
		}
	}
	archived, err := ps.archivedSince(ctx, nil, r.since)
	if err != nil || archived {
		return err == nil
	}
	link, native := ps.agentLink(r.session)
	if !native && (r.native || !ps.Connected(r.session)) {
		return r.native // its next connection is another link
	}
	select {
	case <-ps.done: // another server's workspace now
		return true
	default:
	}
	ps.callsMu.Lock()
	asked := slices.Clone(r.asked)
	ps.callsMu.Unlock()
	var tools []string
	for _, p := range asked {
		if !slices.Contains(tools, p.ToolName) {
			tools = append(tools, p.ToolName)
		}
	}
	text := fmt.Sprintf("AgentRQ could not ask anybody about %s: its database did not answer, so the refusal you got was not a person's. "+
		"Nobody said no. Ask again if you still need it.", strings.Join(tools, ", "))
	if !ps.remembered(r) {
		return true
	}
	if taskID != 0 {
		// Its success says that the database takes writes, so that asking again
		// can work.
		if _, err := ps.reply(ctx, monoflake.ID(taskID).String(), text, nil, nil); err != nil {
			return false
		}
	}
	// Claimed last: a Stop may have dropped it meanwhile.
	ps.callsMu.Lock()
	i := slices.Index(ps.refusals, r)
	if i >= 0 {
		ps.refusals = slices.Delete(ps.refusals, i, i+1)
	}
	ps.callsMu.Unlock()
	if i < 0 {
		return true
	}
	ps.callsMu.Lock()
	for _, p := range asked {
		ps.told = append(ps.told, told{r.session, p, time.Now()})
	}
	ps.callsMu.Unlock()
	// What of the requests did reach the database says nobody waits on it.
	for _, p := range asked {
		if p.ToolCallRowID != 0 {
			ps.markRow(ctx, p.ToolCallRowID, "cancelled")
		}
		if card := openCard(t, p); card != 0 {
			ps.closeLeftCard(ctx, taskID, card)
		}
	}
	if native {
		link.DeliverTask(ctx, taskID, text)
		return true
	}
	ps.tellAgent(ctx, r.session, taskID, text)
	return true
}

// tellAgent sends an MCP agent words of the server's own.
func (ps *WorkspaceServer) tellAgent(ctx context.Context, session string, taskID int64, text string) {
	if _, link := ps.agentLink(session); link {
		return // a native agent's request always names its task
	}
	chat := ""
	if taskID != 0 {
		chat = monoflake.ID(taskID).String()
	}
	// Not "human", as a message of the person's says.
	ps.notifySession(ctx, session, "notifications/claude/channel", map[string]any{
		"content": text,
		"meta":    map[string]string{"chat_id": chat, "message_id": chat, "user": "agentrq", "ts": time.Now().Format(time.RFC3339)},
	})
}
