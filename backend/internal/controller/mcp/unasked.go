// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	zlog "github.com/rs/zerolog/log"
)

// A permission request nobody can be asked about is refused at once, or its
// agent waits for ever. Nothing of it is kept to be asked or allowed later:
// after a database failure its task is only marked, and the poller tells the
// agent working on it to ask again.

const permissionRequestMethod = "notifications/claude/channel/permission_request"

// errNoTask is a request of an agent that has no open task to be asked on.
const errNoTask err = "no task is open"

// errUnchecked is a sender whose access could not be checked.
const errUnchecked err = "the sender could not be checked"

const refusalCheck = "AgentRQ could not ask anybody about a command: its database did not answer. Nobody said no. Ask again if you still need it."

// refusalEvery is the least time between two such words on one task: a card
// that fails every time would otherwise be asked and refused for ever.
const refusalEvery = 10 * time.Minute

// refuseUnasked has the server refuse a call that nobody could be shown. The
// caller has its lock.
func (ps *WorkspaceServer) refuseUnasked(ctx context.Context, call *permissionCall, why error) {
	zlog.Warn().Err(why).Str("request_id", call.p.RequestID).Msg("refusing a permission request nobody can be asked about")
	call.answer, call.refused = entity.PermissionVerdict{Behavior: "deny"}, true
	if row := cmp.Or(call.row, call.p.ToolCallRowID); row != 0 {
		ps.markRow(ctx, row, "cancelled")
		call.row = 0
	}
	taskID, _ := ps.cardPlace(call)
	session, _ := ps.waitsOn(call)
	if errors.Is(why, errNoTask) {
		// A native agent's request always names its task.
		ps.notifySession(ctx, session, "notifications/claude/channel", map[string]any{
			"content": "AgentRQ has no open task to ask about " + call.p.ToolName + " on, so nobody was asked. " +
				"The server refused the request; no person denied it. Set a task ongoing and ask again.",
			"meta": map[string]string{"chat_id": "", "message_id": "", "user": "agentrq", "ts": time.Now().Format(time.RFC3339)},
		})
	} else {
		// With the task unread, the one its session was last on.
		ps.checkSoon(cmp.Or(taskID, ps.lastTaskOf(session)))
	}
	// One that did not reach the agent is held for its stream.
	_ = ps.giveAnswer(ctx, call)
}

// RefuseUnchecked refuses the permission request of a session connected here
// whose sender cannot be checked: an agent sends it once, so one turned away is
// lost. False says that this was not one.
func (ps *WorkspaceServer) RefuseUnchecked(ctx context.Context, sessionID string, data []byte) bool {
	var msg struct {
		Method string                      `json:"method"`
		Params agentlink.PermissionRequest `json:"params"`
	}
	if json.Unmarshal(data, &msg) != nil || msg.Method != permissionRequestMethod || !ps.Connected(sessionID) {
		return false
	}
	ctx = context.WithoutCancel(ctx)
	ps.forgetLastAnswer(sessionID, msg.Params.RequestID)
	// Under no task: one on its card must be found whatever its task.
	call, _, filed, older := ps.fileCall(sessionID, 0, msg.Params)
	for _, c := range older {
		ps.closeCall(ctx, c) // of another command under this id
	}
	if !filed {
		call.lock(nil)
	}
	defer call.unlock()
	switch _, card := ps.cardPlace(call); {
	case call.end != callOpen:
	case call.answer.Behavior != "":
		_ = ps.giveKept(ctx, call) // sent again: it did not hear
	case card == 0: // one on its card goes on waiting
		ps.refuseUnasked(ctx, call, errUnchecked)
	}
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

// checkSoon marks a task for the poller to tell its agent of a refusal.
func (ps *WorkspaceServer) checkSoon(taskID int64) {
	if taskID == 0 {
		return // the hourly check comes as ever
	}
	ps.checksMu.Lock()
	defer ps.checksMu.Unlock()
	if ps.checks == nil {
		ps.checks, ps.checked = map[int64]bool{}, map[int64]time.Time{}
	}
	if time.Since(ps.checked[taskID]) > refusalEvery {
		ps.checks[taskID] = true
	}
}

func (ps *WorkspaceServer) dropCheck(taskID int64) {
	ps.checksMu.Lock()
	defer ps.checksMu.Unlock()
	delete(ps.checks, taskID)
}

// sendRefusalChecks tells the agent of each marked task, once the task can be
// read and while it is still an agent's to work on.
func (ps *WorkspaceServer) sendRefusalChecks(ctx context.Context) {
	ps.checksMu.Lock()
	var marked []int64
	for id := range ps.checks {
		marked = append(marked, id)
	}
	ps.checksMu.Unlock()
	for _, id := range marked {
		t, err := ps.taskRow(ctx, id)
		if err != nil && !errors.Is(err, entity.ErrNotFound) || !ps.IsAgentConnected() {
			continue
		}
		// Unlike the hourly check, this one goes to a turn that still looks cut:
		// one that ended while the database was away could not be marked so.
		send := err == nil && t.Status == "ongoing" && t.Assignee == "agent"
		ps.checksMu.Lock()
		send = send && ps.checks[id] // not stopped meanwhile
		delete(ps.checks, id)
		if send {
			ps.checked[id] = time.Now()
		}
		ps.checksMu.Unlock()
		if send {
			ps.SendChannelNotification(ctx, id, refusalCheck)
		}
	}
}
