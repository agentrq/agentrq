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

// A person takes a task from its agent by rejecting or completing it, by
// moving it to another workspace, or by archiving its workspace: the agent's turn on it ends as at their Stop, and
// what it asks afterwards is put to nobody. An agent closing a task of its own
// workspace takes nothing from itself.

// SetTaken gives the server which closing took a task from its agent, and how
// it closed, 0 for a task not taken. Called before the server is handed out,
// never after.
func (ps *WorkspaceServer) SetTaken(read func(ctx context.Context, taskID int64) (closing int64, status string, err error)) {
	ps.taken = read
}

// takenBy is SetTaken's read: below 0 for a task that cannot be read, whose
// requests are then put to a person, past any rule.
func (ps *WorkspaceServer) takenBy(ctx context.Context, taskID int64) (int64, string) {
	if ps.taken == nil || taskID == 0 {
		return 0, ""
	}
	closing, status, err := ps.taken(ctx, taskID)
	if err != nil {
		zlog.Warn().Err(err).Int64("task_id", taskID).Msg("could not read whether a task was taken from its agent")
		return -1, ""
	}
	return closing, status
}

// EndTakenTurn ends the agent's turn on a task, if a person took it from it.
func (ps *WorkspaceServer) EndTakenTurn(ctx context.Context, taskID int64) {
	ps.endTaken(ctx, taskID)
}

// endTaken is EndTakenTurn, and reports how far the stop got: the zero outcome
// for none made.
func (ps *WorkspaceServer) endTaken(ctx context.Context, taskID int64) StopOutcome {
	// Held from the read to the stop, and passed by every message on its way
	// to the agent: the stop never reaches what was sent after the close, and a
	// closing is stopped once.
	ps.endingMu.Lock()
	defer ps.endingMu.Unlock()
	// Read first: a turn marked before the task was found closed is the one.
	turn := ps.seenTurn(ctx, taskID)
	closing, status := ps.takenBy(ctx, taskID)
	// No turn on a task that has moved away is a wanted one, so it is never
	// remembered as ended: it may come back, and leave again.
	moved := status == taskMovedAway
	if closing <= 0 || !moved && ps.ended[taskID] == closing {
		return StopOutcome{}
	}
	if !moved {
		if ps.ended == nil {
			ps.ended = make(map[int64]int64)
		}
		ps.ended[taskID] = closing
	}
	return ps.stopTaken(ctx, taskID, turn)
}

// endMoved ends the turn on a task just moved out. That is known, so it ends
// though nothing of the task can be read.
func (ps *WorkspaceServer) endMoved(ctx context.Context, taskID int64) StopOutcome {
	ps.endingMu.Lock()
	defer ps.endingMu.Unlock()
	return ps.stopTaken(ctx, taskID, ps.seenTurn(ctx, taskID))
}

// stopTaken stops the turn on a taken task. The caller has endingMu.
func (ps *WorkspaceServer) stopTaken(ctx context.Context, taskID int64, turn *agentlink.CutTurn) StopOutcome {
	// A card the close refused keeps saying so: the Stop would call it
	// cancelled.
	for _, call := range ps.outstandingCalls(taskID) {
		ps.settleClosed(ctx, call)
	}
	// Not StopTask: the close marked what waited for this turn not delivered,
	// as it was written, and what waits now was written since. What waits on a
	// moved task goes with it.
	return ps.cancel(ctx, taskID, true, turn)
}

// seenTurn is the task's marked turn, the zero one, which ends none, for none.
func (ps *WorkspaceServer) seenTurn(ctx context.Context, taskID int64) *agentlink.CutTurn {
	var t agentlink.CutTurn
	if ps.agentSessions != nil {
		t, _, _ = ps.agentSessions.Turn(ctx, taskID)
	}
	return &t
}

// endSeenTurn clears t's mark, and reports whether it was still the one marked.
func (ps *WorkspaceServer) endSeenTurn(ctx context.Context, t agentlink.CutTurn) bool {
	if ps.agentSessions == nil {
		return false
	}
	ours, err := ps.agentSessions.EndTurn(ctx, t)
	if err != nil {
		zlog.Warn().Err(err).Int64("task_id", t.TaskID).Msg("could not mark an ended turn")
	}
	return ours
}

// stopArchived is StopTask for a turn an archive ends, unless the workspace is
// out of the archive by now: what runs then was started since.
func (ps *WorkspaceServer) stopArchived(ctx context.Context, taskID int64) {
	ps.endingMu.Lock()
	defer ps.endingMu.Unlock()
	turn := ps.seenTurn(ctx, taskID)
	if ps.unarchived(ctx) {
		return
	}
	if ps.cancel(ctx, taskID, true, turn).Acted() {
		ps.holdWaiting(ctx, taskID)
	}
}

// unarchived reports that the workspace is known to be out of the archive.
func (ps *WorkspaceServer) unarchived(ctx context.Context) bool {
	if ps.checkArchived == nil {
		return false
	}
	now, _, err := ps.checkArchived(ctx)
	return err == nil && !now
}

// awaitEnding returns once no turn is being ended. A message passes it before
// it is delivered: whatever an ending then reads, it was saved first.
func (ps *WorkspaceServer) awaitEnding() {
	ps.endingMu.Lock()
	defer ps.endingMu.Unlock()
}

// settleClosed is settleFromCard for a call the caller does not hold.
func (ps *WorkspaceServer) settleClosed(ctx context.Context, call *permissionCall) {
	call.lock(nil)
	defer call.unlock()
	ps.settleFromCard(ctx, call)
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
	how := "was " + status + " by the user"
	if status == taskMovedAway {
		how = "is no longer in this workspace"
	}
	return fmt.Sprintf("Task %s %s, so the server refused the request to use %s. Stop working on that task. If this was for another task, reply on that one first and ask again.",
		monoflake.ID(taskID).String(), how, toolName)
}

// movedAway reports whether a task is the account's but in another workspace.
func (ps *WorkspaceServer) movedAway(ctx context.Context, taskID int64) bool {
	closing, status := ps.takenBy(ctx, taskID)
	return closing > 0 && status == taskMovedAway
}

// refuseTaken answers a request made for a task a person took from its agent:
// no, and no card. The caller has the call's lock.
func (ps *WorkspaceServer) refuseTaken(ctx context.Context, call *permissionCall, taskID int64, status string) {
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
	// The person may have been on another server, which cannot reach this one.
	ps.endTurnLater(ctx, session, taskID, ps.EndTakenTurn)
}

// EndWorkspaceTurns ends every turn of the workspace's agents, as it is
// archived: of each task an agent holds, or is working on.
func (ps *WorkspaceServer) EndWorkspaceTurns(ctx context.Context) {
	// Out of the archive already: what runs now was started since.
	if ps.unarchived(ctx) {
		return
	}
	var tasks []int64
	for _, link := range ps.agentLinks() {
		tasks = append(tasks, link.Tasks()...)
	}
	// A turn on record with nobody connected would be handed back later.
	if ps.agentSessions != nil {
		marked, err := ps.agentSessions.MarkedTurns(ctx)
		if err != nil {
			zlog.Warn().Err(err).Int64("workspace_id", ps.workspaceID).Msg("could not list the turns of an archived workspace to stop")
		}
		for _, m := range marked {
			tasks = append(tasks, m.Turn.TaskID)
		}
	}
	// What an MCP agent waits on is withdrawn: the Stop would call it denied by
	// the person, and tell the agent nothing.
	for _, call := range ps.callsWhere(func(*permissionCall) bool { return true }) {
		if taskID, _ := ps.cardPlace(call); taskID != 0 {
			tasks = append(tasks, taskID)
		}
		if !nativeRequest(call.p.RequestID) {
			ps.withdrawArchived(ctx, call)
		}
	}
	slices.Sort(tasks)
	for _, taskID := range slices.Compact(tasks) {
		ps.stopArchived(ctx, taskID)
	}
}

// withdrawArchived closes a waiting call's card and has the server refuse it.
func (ps *WorkspaceServer) withdrawArchived(ctx context.Context, call *permissionCall) {
	call.lock(nil)
	defer call.unlock()
	if call.end != callOpen {
		return
	}
	if taskID, cardID := ps.cardPlace(call); cardID != 0 && ps.updateMessageMetadata != nil {
		// Marked as the close's, or the card reads as answered and the call,
		// its refusal not yet delivered, is forgotten.
		_ = ps.patchMessage(ctx, taskID, cardID, map[string]any{"status": "cancelled", messageMetadataClosed: taskArchived})
	}
	ps.markUnaskedRow(ctx, call, "cancelled")
	ps.refuseArchived(ctx, call)
}

// ownTool reports whether session asks to use a tool of this server, by which
// a taken task's agent can still say something. A native agent's own are
// allowed before they are ever asked about, so one of that name from it is
// somebody else's, as is one this server does not offer.
func (ps *WorkspaceServer) ownTool(session string, p agentlink.PermissionRequest) bool {
	if _, link := ps.agentLink(session); link {
		return false
	}
	name, ok := ps.ownToolName(p.ToolName)
	return ok && (name == "help" || slices.ContainsFunc(ps.tools(), func(t ActionTool) bool { return t.Name == name }))
}
