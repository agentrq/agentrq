// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// A permission request that reaches nobody because the database is away: it is
// kept, and asked again. A read that failed is never taken for "no task", and
// nothing is allowed for it.

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// askLater keeps a call that could not be put to anybody, and asks it again
// until it can, its agent waiting meanwhile. The caller has its lock.
func (ps *WorkspaceServer) askLater(ctx context.Context, call *permissionCall, client clientIdentity) {
	if call.later {
		return // being asked again already
	}
	call.later = true
	ctx, since := context.WithoutCancel(ctx), time.Now()
	zlog.Warn().Str("request_id", call.p.RequestID).Msg("kept a permission request that nobody could be asked about; asking again")
	tries := 0
	ps.tryAgain("mcp: asking for permission again", func() bool {
		tries++
		done, asked := ps.askAgain(ctx, call, since, client, tries == sayTries)
		if asked {
			ps.recheckAllowAll(ctx, call)
		}
		return done
	})
}

// askAgain is one try of askLater, kept since since: done when the call needs
// no other, asked when a person was asked now. The last one refuses a call that
// still cannot be asked.
func (ps *WorkspaceServer) askAgain(ctx context.Context, call *permissionCall, since time.Time, client clientIdentity, last bool) (done, asked bool) {
	call.lock(nil)
	defer call.unlock()
	_, ask := ps.waitsOn(call)
	returned := false
	defer func() {
		call.later = !done
		if !returned {
			ps.askCut(ctx, call, ask) // a panic ends the retries: nobody else would
		}
	}()
	done, asked = ps.tryAsking(ctx, call, since, client, last)
	returned = true
	return done, asked
}

// tryAsking is askAgain for a caller that has the call's lock.
func (ps *WorkspaceServer) tryAsking(ctx context.Context, call *permissionCall, since time.Time, client clientIdentity, last bool) (done, asked bool) {
	if !ps.stillUnasked(call) {
		return true, false
	}
	session, _ := ps.waitsOn(call)
	if _, linked := ps.agentLink(session); ps.replaced(call) || !linked && nativeRequest(call.p.RequestID) {
		// Its agent is gone, or its turn is on its way to be asked elsewhere.
		ps.dropCall(ctx, call)
		return true, false
	}
	if admitted, err := ps.admit(ctx, call); err != nil {
		return ps.askAgainLater(ctx, call, last), false
	} else if !admitted {
		return true, false
	}
	if taskID, _ := ps.cardPlace(call); taskID != 0 {
		_, err := ps.taskRow(ctx, taskID)
		closings := 0
		if err == nil {
			closings, err = ps.closingsOf(ctx, taskID, since)
		}
		switch {
		case errors.Is(err, entity.ErrNotFound):
			ps.refuseUnasked(ctx, call, 0, "Its task was moved or deleted before anybody could be asked", "")
			return true, false
		case err != nil:
			return ps.askAgainLater(ctx, call, last), false
		case closings > 0 && !ps.autoAllows(call.p.AutoAllowName(), call.p.InputPreview): // the rules still allow those
			ps.refuseUnasked(ctx, call, taskID, "Its task was completed or rejected before anybody could be asked", "")
			return true, false
		}
	}
	asked = ps.askCall(ctx, call, client)
	if ps.stillUnasked(call) {
		return ps.askAgainLater(ctx, call, last), false
	}
	return true, asked
}

// admit checks the sender of a call that came while it could not be, and drops
// the call of one who may not use the workspace. The caller has its lock.
func (ps *WorkspaceServer) admit(ctx context.Context, call *permissionCall) (bool, error) {
	if call.admit == nil {
		return true, nil
	}
	admitted, err := call.admit(ctx)
	if err != nil {
		return false, err
	}
	call.admit = nil
	if !admitted {
		ps.dropCall(ctx, call)
	}
	return admitted, nil
}

// dropCall ends a call that nobody is to answer: nothing of it may go on saying
// that it waits for a person. The caller has its lock.
func (ps *WorkspaceServer) dropCall(ctx context.Context, call *permissionCall) {
	ps.markCallRow(ctx, call, "cancelled")
	ps.closeLocked(ctx, call)
}

// stillUnasked reports whether a call waits for somebody to be asked: it has no
// card and no answer.
func (ps *WorkspaceServer) stillUnasked(c *permissionCall) bool {
	_, cardID := ps.cardPlace(c)
	return c.end == callOpen && c.answer.Behavior == "" && cardID == 0
}

// askAgainLater is done for the last try, which refuses the call.
func (ps *WorkspaceServer) askAgainLater(ctx context.Context, call *permissionCall, last bool) (done bool) {
	if last {
		taskID, _ := ps.cardPlace(call)
		ps.refuseUnasked(ctx, call, taskID, "The server could not reach its database for about an hour", "You may ask again.")
	}
	return last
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

// permissionRequestMethod is how an MCP agent relays a permission request.
const permissionRequestMethod = "notifications/claude/channel/permission_request"

// Connected reports whether a session is one of this server's.
func (ps *WorkspaceServer) Connected(sessionID string) bool {
	return ps.mcpSession(sessionID) != nil
}

// KeepPermissionRequest keeps a permission request of a session connected here
// whose sender cannot be checked, as the database is away: an agent sends it
// once, so one turned away is lost. It is asked once admit says that the sender
// may still use the workspace, and dropped if admit says no. False for what is
// not such a request.
func (ps *WorkspaceServer) KeepPermissionRequest(ctx context.Context, sessionID string, data []byte, admit func(context.Context) (bool, error)) bool {
	var msg struct {
		Method string                      `json:"method"`
		Params agentlink.PermissionRequest `json:"params"`
	}
	if json.Unmarshal(data, &msg) != nil || msg.Method != permissionRequestMethod || !ps.Connected(sessionID) {
		return false
	}
	ps.relayFrom(context.WithoutCancel(ctx), sessionID, msg.Params, clientIdentity{}, admit)
	return true
}
