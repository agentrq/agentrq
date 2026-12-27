// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
)

// A person takes a task from its agent by rejecting or completing it, or by
// archiving its workspace: the agent's turn on it ends as at their Stop, and
// what it asks afterwards is put to nobody. An agent closing a task of its own
// workspace takes nothing from itself.

// SetTaken gives the server which closing took a task from its agent, and how
// it closed, 0 for a task not taken. Called before the server is handed out,
// never after.
func (ps *WorkspaceServer) SetTaken(read func(ctx context.Context, taskID int64) (closing int64, status string, err error)) {
	ps.taken = read
}

// takenBy is SetTaken's read, 0 also for a task that cannot be read: it is
// then treated as before, and an allow still waits on a person.
func (ps *WorkspaceServer) takenBy(ctx context.Context, taskID int64) (int64, string) {
	if ps.taken == nil || taskID == 0 {
		return 0, ""
	}
	closing, status, err := ps.taken(ctx, taskID)
	if err != nil {
		zlog.Warn().Err(err).Int64("task_id", taskID).Msg("could not read whether a task was taken from its agent")
		return 0, ""
	}
	return closing, status
}

// EndTakenTurn ends the agent's turn on a task, if a person took it from it.
func (ps *WorkspaceServer) EndTakenTurn(ctx context.Context, taskID int64) {
	closing, _ := ps.takenBy(ctx, taskID)
	if closing == 0 {
		return
	}
	ps.endedMu.Lock()
	if ps.ended == nil {
		ps.ended = make(map[int64]int64)
	}
	ps.ended[taskID] = closing
	ps.endedMu.Unlock()
	// A card the close refused keeps saying so: the Stop would call it
	// cancelled.
	for _, call := range ps.outstandingCalls(taskID) {
		ps.settleClosed(ctx, call)
	}
	ps.StopTask(ctx, taskID)
}

// settleClosed is settleFromCard for a call the caller does not hold.
func (ps *WorkspaceServer) settleClosed(ctx context.Context, call *permissionCall) {
	call.lock(nil)
	defer call.unlock()
	ps.settleFromCard(ctx, call)
}

// endedHere reports whether the turn that ran as closing took the task was
// ended here: a later one was started by words sent with the rejection.
func (ps *WorkspaceServer) endedHere(taskID, closing int64) bool {
	ps.endedMu.Lock()
	defer ps.endedMu.Unlock()
	return ps.ended[taskID] == closing
}

// endTurnLater ends a native agent's turn for a request it made, from under
// the request's lock, which StopTask would wait for.
func (ps *WorkspaceServer) endTurnLater(ctx context.Context, sessionID string, taskID int64, end func(context.Context, int64)) {
	if _, link := ps.agentLink(sessionID); link {
		ctx = context.WithoutCancel(ctx)
		recovery.Go("mcp: ending the turn of a task taken from its agent", func() { end(ctx, taskID) })
	}
}

// takenRefusalText says to an agent why its request got a no.
func takenRefusalText(taskID int64, status, toolName string) string {
	return fmt.Sprintf("Task %s was %s by the user, so the server refused the request to use %s. Stop working on that task.",
		monoflake.ID(taskID).String(), status, toolName)
}

// refuseTaken answers a request made for a task a person took from its agent:
// no, and no card. The caller has the call's lock.
func (ps *WorkspaceServer) refuseTaken(ctx context.Context, call *permissionCall, taskID, closing int64, status string) {
	ps.markUnaskedRow(ctx, call, "cancelled")
	call.answer, call.refused = entity.PermissionVerdict{Behavior: "deny"}, true
	session, _ := ps.waitsOn(call)
	// A native link gets the no alone: words would start it another turn.
	if _, link := ps.agentLink(session); !link {
		chat := monoflake.ID(taskID).String()
		ps.notifySession(ctx, session, "notifications/claude/channel", map[string]any{
			"content": takenRefusalText(taskID, status, call.p.ToolName),
			"meta":    map[string]string{"chat_id": chat, "message_id": chat, "user": "agentrq", "ts": time.Now().Format(time.RFC3339)},
		})
	}
	_ = ps.giveAnswer(ctx, call)
	// Ended on the server the person was on, not this one: end it now.
	if !ps.endedHere(taskID, closing) {
		ps.endTurnLater(ctx, session, taskID, ps.EndTakenTurn)
	}
}

// EndWorkspaceTurns ends every turn of the workspace's agents, as it is
// archived: of each task an agent holds, or is working on.
func (ps *WorkspaceServer) EndWorkspaceTurns(ctx context.Context) {
	var tasks []int64
	for _, link := range ps.agentLinks() {
		tasks = append(tasks, link.Tasks()...)
	}
	if ps.listTasks != nil {
		open, err := ps.listTasks(ctx, ListTasksFilter{Status: []string{"ongoing", "blocked"}})
		if err != nil {
			zlog.Warn().Err(err).Int64("workspace_id", ps.workspaceID).Msg("could not list the tasks of an archived workspace to stop")
		}
		for _, t := range open {
			tasks = append(tasks, t.ID)
		}
	}
	slices.Sort(tasks)
	for _, taskID := range slices.Compact(tasks) {
		ps.StopTask(ctx, taskID)
	}
}

// ownTool reports whether p asks to use a tool of this server.
func (ps *WorkspaceServer) ownTool(p agentlink.PermissionRequest) bool {
	_, ok := ps.ownToolName(p.ToolName)
	return ok
}
