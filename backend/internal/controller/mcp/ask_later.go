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
type keptRequest struct {
	session string
	p       agentlink.PermissionRequest
	client  clientIdentity
	since   time.Time // when it was first asked
	seq     uint64    // the order it arrived in
	again   bool      // asked before, and kept

	// about is the task it was about when first asked, if that was known: only
	// ever a reason to refuse it.
	about int64
	row   int64         // the tool call row made for it
	wait  time.Duration // since the last try
	// admit checks the sender, when the request came while it could not be.
	admit func(context.Context) (bool, error)
	filed bool // a call was made of it
}

// keptFor is how long a request is kept before it is refused.
var keptFor = time.Hour

// permissionRequestMethod is how an MCP agent relays a permission request.
const permissionRequestMethod = "notifications/claude/channel/permission_request"

// arrived is a request as it first comes.
func (ps *WorkspaceServer) arrived(session string, p agentlink.PermissionRequest, client clientIdentity) *keptRequest {
	ps.callsMu.Lock()
	defer ps.callsMu.Unlock()
	ps.keptSeq++
	return &keptRequest{session: session, p: p, client: client, since: time.Now(), seq: ps.keptSeq}
}

// takeKept has k stand for what was kept of it, so that whoever comes first, the
// agent asking again or the next try, is the one that asks. A request of its
// session under its id that says something else is replaced by it.
func (ps *WorkspaceServer) takeKept(ctx context.Context, k *keptRequest) {
	var replaced []*keptRequest
	ps.callsMu.Lock()
	ps.kept = slices.DeleteFunc(ps.kept, func(o *keptRequest) bool {
		if o.seq >= k.seq || o.p.RequestID != k.p.RequestID {
			return false
		}
		if o.p.SameCall(k.p) {
			k.again = true
			if o.since.Before(k.since) {
				k.since = o.since
			}
			k.about, k.row = cmp.Or(o.about, k.about), cmp.Or(o.row, k.row)
			return true
		}
		if o.session != k.session {
			return false
		}
		replaced = append(replaced, o)
		return true
	})
	ps.callsMu.Unlock()
	for _, o := range replaced {
		ps.cancelKeptRow(ctx, o)
	}
}

func (ps *WorkspaceServer) cancelKeptRow(ctx context.Context, k *keptRequest) {
	if row := cmp.Or(k.row, k.p.ToolCallRowID); row != 0 {
		ps.markRow(ctx, row, "cancelled")
	}
}

// keep has a request asked again later. It ends with this server: one closed,
// or given to another instance, writes nothing more.
func (ps *WorkspaceServer) keep(ctx context.Context, k *keptRequest) {
	ctx = context.WithoutCancel(ctx)
	k.again = true
	k.wait = min(max(2*k.wait, sayAgain), 30*sayAgain)
	ps.takeKept(ctx, k)
	ps.callsMu.Lock()
	ps.kept = append(ps.kept, k)
	ps.callsMu.Unlock()
	recovery.Go("mcp: asking for permission again", func() {
		select {
		case <-ps.stopping:
		case <-ps.done:
		case <-time.After(k.wait):
			if ps.unkeep(k) {
				ps.tryKept(ctx, k)
			}
		}
	})
}

// unkeep takes k from what is kept, false when somebody else has.
func (ps *WorkspaceServer) unkeep(k *keptRequest) bool {
	ps.callsMu.Lock()
	defer ps.callsMu.Unlock()
	n := len(ps.kept)
	ps.kept = slices.DeleteFunc(ps.kept, func(o *keptRequest) bool { return o == k })
	return len(ps.kept) < n
}

// tryKept puts a kept request through the door again: its sender first.
func (ps *WorkspaceServer) tryKept(ctx context.Context, k *keptRequest) {
	// A native agent that is gone, or whose turn moved, is asked for by what
	// took it over, and closed by what tore it down: nothing is written here.
	if _, linked := ps.agentLink(k.session); !linked && nativeRequest(k.p.RequestID) {
		return
	}
	expired := time.Since(k.since) > keptFor
	if k.admit != nil {
		admitted, err := k.admit(ctx)
		switch {
		case err != nil && !expired:
			ps.keep(ctx, k)
			return
		case err == nil && !admitted:
			ps.cancelKeptRow(ctx, k)
			return
		}
		k.admit = nil
	}
	if expired {
		ps.giveUp(ctx, k)
		return
	}
	done := false
	// A panic before there is a call would lose it: one after ends it there.
	defer func() {
		if !done && !k.filed {
			ps.keep(ctx, k)
		}
	}()
	ps.askRequest(ctx, k)
	done = true
}

// giveUp refuses a request kept for too long.
func (ps *WorkspaceServer) giveUp(ctx context.Context, k *keptRequest) {
	call, _, filed, older := ps.fileCall(k.session, k.about, k.p)
	for _, c := range older {
		ps.closeCall(ctx, c)
	}
	if !filed {
		return // asked meanwhile
	}
	defer call.unlock()
	call.row = k.row
	ps.refuseUnasked(ctx, call, k.about, "The server could not reach its database for about an hour", "You may ask again.")
}

// keepCall keeps a call that could not be put to anybody, and forgets the rest
// of it: asked again, it reads everything again. The caller has its lock.
func (ps *WorkspaceServer) keepCall(ctx context.Context, call *permissionCall, client clientIdentity) {
	zlog.Warn().Str("request_id", call.p.RequestID).Msg("kept a permission request that nobody could be asked about; asking again")
	session, _ := ps.waitsOn(call)
	taskID, _ := ps.cardPlace(call)
	k := &keptRequest{
		session: session, p: call.p, client: client, since: call.since, seq: call.seq,
		about: cmp.Or(call.about, taskID), row: call.row, wait: call.wait,
	}
	ps.endCall(call, callClosed)
	ps.keep(ctx, k)
}

// stillWanted is what a kept request is checked for before anything answers it,
// with everything read as it is now. False when it was refused or kept again.
// The caller has the call's lock.
func (ps *WorkspaceServer) stillWanted(ctx context.Context, call *permissionCall, taskID int64, client clientIdentity) bool {
	if ps.rules != nil {
		rules, err := ps.rules(ctx)
		if err != nil {
			ps.keepCall(ctx, call, client)
			return false
		}
		ps.UpdateAutoAllowedTools(rules)
	}
	if about := cmp.Or(call.about, taskID); about != 0 {
		_, err := ps.taskRow(ctx, about)
		closings := 0
		// The rules allow on a closed task what they allow on an open one.
		if err == nil && !ps.autoAllows(call.p.AutoAllowName(), call.p.InputPreview) {
			closings, err = ps.closingsOf(ctx, about, call.since)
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
func (ps *WorkspaceServer) unkeepAsCalls(which func(*keptRequest) bool) {
	var taken []*keptRequest
	ps.callsMu.Lock()
	ps.kept = slices.DeleteFunc(ps.kept, func(k *keptRequest) bool {
		if !which(k) {
			return false
		}
		taken = append(taken, k)
		return true
	})
	ps.callsMu.Unlock()
	for _, k := range taken {
		if call, _, filed, _ := ps.fileCall(k.session, k.about, k.p); filed {
			call.row = cmp.Or(k.row, k.p.ToolCallRowID)
			call.unlock()
		}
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
	ps.keep(ctx, k)
	return true
}
