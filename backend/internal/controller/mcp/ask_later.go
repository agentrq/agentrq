// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// A permission request that reaches nobody because the database is away: it is
// kept, as what was asked and when, and put through the same door again. A
// read that failed is never taken for "no task", and nothing is allowed for it.

package mcp

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
)

// keptRequest is a permission request on its way to be asked. While it is kept
// it is no call: nothing answers, allows or shows it until it has been asked.
// One that was kept goes on only while it is in ps.kept.
type keptRequest struct {
	session string
	p       agentlink.PermissionRequest
	client  clientIdentity
	since   time.Time // when it was first asked
	until   time.Time // when it is given up on
	// step is its first wait, set as it arrives: a test changes the default
	// while an earlier test's requests are still tried.
	step    time.Duration
	seq     uint64 // the order it arrived in
	again   bool   // asked before, and kept
	waiting bool   // it is in ps.kept, and goes on only while it is

	// about is the task it was about when first asked, if that was known; of
	// that, or the one its session was on: allow-all answers it for that one.
	about, of int64
	row       int64         // the tool call row made for it
	wait      time.Duration // since the last try
	// admit checks the sender, when the request came while it could not be.
	admit func(context.Context) (bool, error)
	filed bool // a call was made of it
}

// rulesTimeout is how long reading the rules for a kept request may take.
const rulesTimeout = 10 * time.Second

// keptFor is how long a request is kept before it is refused.
var keptFor = time.Hour

// permissionRequestMethod is how an MCP agent relays a permission request.
const permissionRequestMethod = "notifications/claude/channel/permission_request"

// arrived is a request as it first comes.
func (ps *WorkspaceServer) arrived(session string, p agentlink.PermissionRequest, client clientIdentity) *keptRequest {
	ps.callsMu.Lock()
	defer ps.callsMu.Unlock()
	ps.keptSeq++
	now := time.Now()
	return &keptRequest{session: session, p: p, client: client, since: now, until: now.Add(keptFor), step: sayAgain, seq: ps.keptSeq}
}

// takeKeptLocked has k stand for what was kept of it, so that whoever comes
// first, the agent asking again or the next try, is the one that asks. A request
// of its session under its id that says something else is replaced by it, and
// returned. The caller has callsMu.
func (ps *WorkspaceServer) takeKeptLocked(k *keptRequest) (replaced []*keptRequest) {
	ps.kept = slices.DeleteFunc(ps.kept, func(o *keptRequest) bool {
		if o == k {
			return true
		}
		if o.seq >= k.seq || o.p.RequestID != k.p.RequestID {
			return false
		}
		// A sender still to be checked stands for no other session's.
		if o.p.SameCall(k.p) && (o.session == k.session || k.admit == nil) {
			k.again = true
			if o.since.Before(k.since) {
				k.since, k.until = o.since, o.until
			}
			k.about, k.of, k.row = cmp.Or(o.about, k.about), cmp.Or(o.of, k.of), cmp.Or(o.row, k.row)
			return true
		}
		if o.session != k.session {
			return false
		}
		replaced = append(replaced, o)
		return true
	})
	return replaced
}

// hasCallLocked reports whether a call of p is open. The caller has callsMu.
func (ps *WorkspaceServer) hasCallLocked(p agentlink.PermissionRequest) bool {
	return slices.ContainsFunc(ps.calls, func(c *permissionCall) bool { return c.p.RequestID == p.RequestID && c.p.SameCall(p) })
}

// fileKept makes the call of a request, in place of what was kept of it, locked
// when new: ok is false for one that something ended meanwhile. A sender still
// to be checked is given no call that is open already.
func (ps *WorkspaceServer) fileKept(ctx context.Context, k *keptRequest, taskID int64) (call *permissionCall, ask int, filed bool, older []*permissionCall, ok bool) {
	ps.callsMu.Lock()
	ended := k.waiting && !slices.Contains(ps.kept, k)
	var replaced []*keptRequest
	if !ended {
		replaced = ps.takeKeptLocked(k)
		k.waiting = false
		if ended = k.admit != nil && ps.hasCallLocked(k.p); !ended {
			call, ask, filed, older = ps.fileCallLocked(k.session, taskID, k.p)
		}
	}
	ps.callsMu.Unlock()
	ps.cancelKeptRows(ctx, replaced)
	return call, ask, filed, older, !ended
}

func (ps *WorkspaceServer) cancelKeptRows(ctx context.Context, all []*keptRequest) {
	for _, k := range all {
		if row := cmp.Or(k.row, k.p.ToolCallRowID); row != 0 {
			ps.markRow(ctx, row, "cancelled")
		}
	}
}

// keep has a request asked again later.
func (ps *WorkspaceServer) keep(ctx context.Context, k *keptRequest) {
	ps.callsMu.Lock()
	replaced := ps.keepLocked(k)
	ps.callsMu.Unlock()
	ps.cancelKeptRows(ctx, replaced)
	ps.later(ctx, k)
}

// keepLocked puts k with the kept ones. The caller has callsMu.
func (ps *WorkspaceServer) keepLocked(k *keptRequest) (replaced []*keptRequest) {
	k.again = true
	replaced = ps.takeKeptLocked(k)
	k.waiting = true
	ps.kept = append(ps.kept, k)
	return replaced
}

// later tries a kept request after a while. It ends with this server: one
// closed, or given to another instance, writes nothing more.
func (ps *WorkspaceServer) later(ctx context.Context, k *keptRequest) {
	ctx = context.WithoutCancel(ctx)
	k.wait = min(max(2*k.wait, k.step), 30*k.step)
	recovery.Go("mcp: asking for permission again", func() {
		select {
		case <-ps.stopping:
		case <-ps.done:
		case <-time.After(k.wait):
			ps.tryKept(ctx, k)
		}
	})
}

// unkeep takes k from what is kept, false when it is not there any more.
func (ps *WorkspaceServer) unkeep(k *keptRequest) bool {
	ps.callsMu.Lock()
	defer ps.callsMu.Unlock()
	n := len(ps.kept)
	ps.kept = slices.DeleteFunc(ps.kept, func(o *keptRequest) bool { return o == k })
	return len(ps.kept) < n
}

func (ps *WorkspaceServer) stillKept(k *keptRequest) bool {
	ps.callsMu.Lock()
	defer ps.callsMu.Unlock()
	return slices.Contains(ps.kept, k)
}

// tryKept puts a kept request through the door again: its sender first. It
// stays kept until a call is made of it, so what ends requests still finds it.
func (ps *WorkspaceServer) tryKept(ctx context.Context, k *keptRequest) {
	if !ps.stillKept(k) {
		return
	}
	// A native agent that is gone, or whose turn moved, is asked for by what
	// took it over, and closed by what tore it down: nothing is written here.
	if _, linked := ps.agentLink(k.session); !linked && nativeRequest(k.p.RequestID) {
		ps.unkeep(k)
		return
	}
	expired := time.Now().After(k.until)
	if k.admit != nil {
		admitted, err := k.admit(ctx)
		switch {
		case err != nil && !expired:
			ps.later(ctx, k)
			return
		case err == nil && !admitted:
			if ps.unkeep(k) {
				ps.cancelKeptRows(ctx, []*keptRequest{k})
			}
			return
		case err == nil:
			k.admit = nil
		}
	}
	if expired {
		ps.giveUp(ctx, k)
		return
	}
	done := false
	// A panic before there is a call leaves it kept: one after ends it there.
	defer func() {
		if !done && !k.filed {
			ps.later(ctx, k)
		}
	}()
	ps.askRequest(ctx, k)
	done = true
}

// giveUp refuses a request kept for too long. One whose sender was never
// checked gets the no, and nothing is written on a task for it.
func (ps *WorkspaceServer) giveUp(ctx context.Context, k *keptRequest) {
	call, _, filed, older, ok := ps.fileKept(ctx, k, k.about)
	if !ok {
		return
	}
	for _, c := range older {
		ps.closeCall(ctx, c)
	}
	if !filed {
		return // asked meanwhile
	}
	defer call.unlock()
	call.row = k.row
	taskID := k.about
	if k.admit != nil {
		taskID = 0
	} else {
		ps.placeStored(ctx, call, taskID)
	}
	ps.refuseUnasked(ctx, call, taskID, "The server could not reach its database for about an hour", "You may ask again.")
}

// placeStored gives a call its card when one was stored although the write said
// that it had failed.
func (ps *WorkspaceServer) placeStored(ctx context.Context, call *permissionCall, taskID int64) {
	if taskID == 0 {
		return
	}
	if t, err := ps.getTask(ctx, taskID); err == nil {
		if cardID := openCard(t, call.p); cardID != 0 {
			ps.placeCall(call, taskID, cardID)
		}
	}
}

// keepCall keeps a call that could not be put to anybody, and forgets the rest
// of it: asked again, it reads everything again. One whose id its agent used
// since for something else is dropped. The caller has its lock.
func (ps *WorkspaceServer) keepCall(ctx context.Context, call *permissionCall, client clientIdentity) {
	zlog.Warn().Str("request_id", call.p.RequestID).Msg("kept a permission request that nobody could be asked about; asking again")
	session, _ := ps.waitsOn(call)
	taskID, _ := ps.cardPlace(call)
	k := new(keptRequest)
	*k = call.from
	k.session, k.p, k.client = session, call.p, client
	k.about, k.row = cmp.Or(k.about, taskID), call.row
	k.of = cmp.Or(k.of, k.about, ps.lastTaskOf(session))
	k.waiting, k.filed = false, false
	ps.callsMu.Lock()
	gone := call.replacedAt != 0 && call.replacedAt == call.asks
	ps.endCallLocked(call, callClosed)
	var replaced []*keptRequest
	if !gone {
		replaced = ps.keepLocked(k)
	}
	ps.callsMu.Unlock()
	if gone {
		ps.cancelKeptRows(ctx, []*keptRequest{k})
		return
	}
	ps.cancelKeptRows(ctx, replaced)
	ps.later(ctx, k)
}

// lastTaskOf is the task a session was last seen on, 0 for none: what is
// remembered of it, for when nothing can be read.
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

// reloadRules reads the rules as stored. The lock is held across the read, so
// that a rule changed meanwhile is not put back over.
func (ps *WorkspaceServer) reloadRules(ctx context.Context) error {
	if ps.rules == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, rulesTimeout)
	defer cancel()
	ps.autoAllowedToolsMu.Lock()
	defer ps.autoAllowedToolsMu.Unlock()
	rules, err := ps.rules(ctx)
	if err == nil {
		ps.autoAllowedTools = rules
	}
	return err
}

// stillWanted is what a kept request is checked for before anything answers it,
// with everything read as it is now. False when it was refused or kept again.
// The caller has the call's lock.
func (ps *WorkspaceServer) stillWanted(ctx context.Context, call *permissionCall, taskID int64, client clientIdentity) bool {
	if ps.reloadRules(ctx) != nil {
		ps.keepCall(ctx, call, client)
		return false
	}
	// Allow-all answers it only for the task it was asked for.
	call.elsewhere = taskID != call.from.of
	if about := cmp.Or(call.from.about, taskID); about != 0 {
		_, err := ps.taskRow(ctx, about)
		closings := 0
		// The rules allow on a closed task what they allow on an open one.
		if err == nil && !ps.autoAllows(call.p.AutoAllowName(), call.p.InputPreview) {
			closings, err = ps.closingsOf(ctx, about, call.from.since)
		}
		switch {
		case errors.Is(err, entity.ErrNotFound):
			ps.refuseUnasked(ctx, call, 0, "Its task was moved or deleted before anybody could be asked", "")
			return false
		case err != nil:
			ps.keepCall(ctx, call, client)
			return false
		case closings > 0:
			ps.refuseUnasked(ctx, call, about, "Its task was completed or rejected before anybody could be asked", "")
			return false
		}
	}
	if taskID == 0 {
		return true
	}
	// A card stored although its write failed: whatever answers, answers it.
	task, err := ps.getTask(ctx, taskID)
	if errors.Is(err, entity.ErrNotFound) {
		return true
	}
	if err != nil {
		ps.keepCall(ctx, call, client)
		return false
	}
	if cardID := openCard(task, call.p); cardID != 0 {
		ps.placeCall(call, taskID, cardID)
		// No page heard of it.
		_ = ps.patchMessage(ctx, taskID, cardID, map[string]any{})
	}
	return true
}

// unkeepAsCalls makes calls of the kept requests which picks, so that what
// closes or refuses a task's calls reaches them too.
func (ps *WorkspaceServer) unkeepAsCalls(ctx context.Context, which func(*keptRequest) bool) {
	type made struct {
		call *permissionCall
		k    *keptRequest
	}
	var all []made
	ps.callsMu.Lock()
	var taken []*keptRequest
	ps.kept = slices.DeleteFunc(ps.kept, func(k *keptRequest) bool {
		if !which(k) {
			return false
		}
		taken = append(taken, k)
		return true
	})
	for _, k := range taken {
		if k.admit != nil && ps.hasCallLocked(k.p) {
			continue // the open one is what is closed
		}
		if call, _, filed, _ := ps.fileCallLocked(k.session, k.about, k.p); filed {
			all = append(all, made{call, k})
		}
	}
	ps.callsMu.Unlock()
	for _, m := range all {
		ps.placeStored(ctx, m.call, m.k.about)
		m.call.row = cmp.Or(m.k.row, m.k.p.ToolCallRowID)
		m.call.unlock()
	}
}

// refuseUnasked refuses a call that nobody was shown, and says why: on its
// task, if it has one to say it on, and to an MCP agent. A native agent gets
// the no alone, as words would start it another turn. The caller has its lock.
func (ps *WorkspaceServer) refuseUnasked(ctx context.Context, call *permissionCall, taskID int64, why, next string) {
	call.answer, call.refused = entity.PermissionVerdict{Behavior: "deny"}, true
	ps.markCallRow(ctx, call, "cancelled")
	text := why + ", so nobody was asked for permission to use " + call.p.ToolName +
		". The server refused the request; no person denied it."
	if next != "" {
		text += " " + next
	}
	ps.tellRefused(ctx, call, taskID, text, false)
	_ = ps.giveAnswer(ctx, call)
}

// Connected reports whether a session is one of this server's.
func (ps *WorkspaceServer) Connected(sessionID string) bool {
	return ps.mcpSession(sessionID) != nil
}

// KeepPermissionRequest keeps a permission request of a session connected here
// whose sender cannot be checked, as the database is away: an agent sends it
// once, so one turned away is lost. Nothing of this server's is given to the
// sender before admit says that it may still use the workspace, and the request
// is dropped if admit says no. False for what is not such a request.
func (ps *WorkspaceServer) KeepPermissionRequest(ctx context.Context, sessionID string, data []byte, admit func(context.Context) (bool, error)) bool {
	var msg struct {
		Method string                      `json:"method"`
		Params agentlink.PermissionRequest `json:"params"`
	}
	if json.Unmarshal(data, &msg) != nil || msg.Method != permissionRequestMethod || !ps.Connected(sessionID) {
		return false
	}
	p := msg.Params
	ps.forgetLastAnswer(sessionID, p.RequestID)
	// Its old cards answer what was asked then, not this.
	ps.callsMu.Lock()
	for _, c := range ps.calls {
		if c.session == sessionID && c.p.RequestID == p.RequestID && !c.p.SameCall(p) {
			c.replacedAt = c.asks
		}
	}
	ps.callsMu.Unlock()
	k := ps.arrived(sessionID, p, clientIdentity{})
	k.about, k.admit = ps.knownTask(ctx, sessionID, p.TaskID), admit
	k.of = cmp.Or(k.about, ps.lastTaskOf(sessionID))
	ps.keep(ctx, k)
	return true
}
