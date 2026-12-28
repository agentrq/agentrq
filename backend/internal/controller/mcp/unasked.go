// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"sync"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/mustafaturan/monoflake"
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
		ps.checkSoon(cmp.Or(taskID, ps.lastTaskOf(session)), check{word: refusalCheck, session: session})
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
	// Only its own, on the same task: a sender who cannot be checked is shown
	// to be nobody else.
	taskID := cmp.Or(monoflake.IDFromBase62(msg.Params.TaskID).Int64(), ps.lastTaskOf(sessionID))
	call, _, filed, older := ps.fileCall(sessionID, taskID, msg.Params, true)
	for _, c := range older {
		ps.closeCall(ctx, c) // of another command or task under this id
	}
	if !filed {
		call.lock(nil)
	}
	defer call.unlock()
	// One on its card goes on waiting.
	if _, card := ps.cardPlace(call); call.end == callOpen && card == 0 {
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

// check is a word the poller owes the agent of a task.
type check struct {
	word    string
	session string // whose request it was, told should the server be let go first
	// deny are requests nobody holds any more, each owed a no.
	deny []string
}

// checkSoon marks a task for the poller to tell its agent of a refusal.
func (ps *WorkspaceServer) checkSoon(taskID int64, c check) {
	if taskID == 0 {
		return // the hourly check comes as ever
	}
	ps.checksMu.Lock()
	defer ps.checksMu.Unlock()
	if ps.checks == nil {
		ps.checks, ps.checked = map[int64]check{}, map[int64]time.Time{}
	}
	have, marked := ps.checks[taskID]
	// A no for a lost request is not held back: without its word it reads as
	// a person's.
	if !marked && len(c.deny) == 0 && time.Since(ps.checked[taskID]) <= refusalEvery {
		return
	}
	c.deny = append(have.deny, c.deny...)
	c.word, c.session = cmp.Or(c.word, have.word), cmp.Or(c.session, have.session)
	ps.checks[taskID] = c
}

func (ps *WorkspaceServer) dropCheck(taskID int64) {
	ps.checksMu.Lock()
	defer ps.checksMu.Unlock()
	delete(ps.checks, taskID)
}

// takeCheck takes a task's mark, and says whether it was still there.
func (ps *WorkspaceServer) takeCheck(taskID int64) bool {
	ps.checksMu.Lock()
	defer ps.checksMu.Unlock()
	if _, marked := ps.checks[taskID]; !marked {
		return false
	}
	delete(ps.checks, taskID)
	ps.checked[taskID] = time.Now()
	return true
}

// keepCheck puts back a mark nobody could be told of.
func (ps *WorkspaceServer) keepCheck(taskID int64, c check) {
	ps.checksMu.Lock()
	defer ps.checksMu.Unlock()
	if _, marked := ps.checks[taskID]; !marked && ps.checks != nil {
		ps.checks[taskID] = c
	}
}

// takeChecks takes every mark.
func (ps *WorkspaceServer) takeChecks() map[int64]check {
	ps.checksMu.Lock()
	defer ps.checksMu.Unlock()
	taken := ps.checks
	ps.checks = nil // made anew, with checked, by the next mark
	return taken
}

// wantedKey carries, on a message's context, whether it is still to be sent,
// asked as it is queued for its agent.
type wantedKey struct{}

func stillWanted(ctx context.Context) bool {
	wanted, ok := ctx.Value(wantedKey{}).(func() bool)
	return !ok || wanted()
}

// sendRefusalChecks tells the agent of each marked task, once the task can be
// read and while it is still an agent's to work on.
func (ps *WorkspaceServer) sendRefusalChecks(ctx context.Context) {
	ps.checksMu.Lock()
	marked := maps.Clone(ps.checks)
	ps.checksMu.Unlock()
	for id, c := range marked {
		t, err := ps.taskRow(ctx, id)
		switch {
		case err != nil && !errors.Is(err, entity.ErrNotFound) || !ps.IsAgentConnected():
		case err != nil || t.Status != "ongoing" || t.Assignee != "agent":
			ps.dropCheck(id)
		case len(c.deny) > 0:
			if ps.takeCheck(id) && !ps.tellAgent(ctx, t, c.deny, c.word) {
				ps.keepCheck(id, c)
			}
		default:
			// The mark is taken only as the word is queued for the task's
			// agent: a Stop made until then drops it, and with no agent there
			// it stays. Unlike the hourly check, it goes to a turn that still
			// looks cut: one that ended while the database was away could not
			// be marked so.
			wanted := sync.OnceValue(func() bool { return ps.takeCheck(id) })
			ps.SendChannelNotification(context.WithValue(ctx, wantedKey{}, wanted), id, c.word)
		}
	}
}
