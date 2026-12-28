// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"context"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
)

// link is the engine as the workspace server sees it. Every method returns
// promptly: whatever waits on the agent runs on a goroutine of its own.
type link struct{ e *engineV1 }

var _ agentlink.Link = (*link)(nil)

func (l *link) ID() string { return l.e.linkID }

func (l *link) Token() string { return l.e.c.Token() }

func (l *link) DeliverTask(ctx context.Context, taskID int64, content string, attachments ...agentlink.Attachment) {
	brief, offer := agentlink.TaskOfferOf(ctx)
	l.e.q.queue(delivery{taskID: taskID, content: content, command: agentlink.TypedOf(ctx),
		messages: agentlink.MessagesOf(ctx), attachments: attachments, offer: offer, brief: brief,
		check: agentlink.IsStatusCheck(ctx)})
}

// CancelTask is Stop: anything queued for the task is skipped, and a running
// turn is told to stop, which ends it with the cancelled note.
func (l *link) CancelTask(_ context.Context, taskID int64) bool {
	had := l.e.q.cancel(taskID)
	if s := l.e.busySession(taskID); s != nil {
		l.e.cancelTurn(s)
		had = true
	}
	return had
}

// Tasks lists the tasks with a turn queued or running here.
func (l *link) Tasks() []int64 { return l.e.q.tasks() }

// cancelTurn asks the agent to stop the session's running turn.
func (e *engineV1) cancelTurn(s *session) {
	e.sendCancel(s)
	e.settlePermissions(s.id)
	e.settleAfterCancel(s)
}

// sendCancel tells the agent to stop, and notes that the turn's end is then
// not the agent's own.
func (e *engineV1) sendCancel(s *session) {
	e.mu.Lock()
	s.stopSent = true
	e.mu.Unlock()
	_ = e.peer.notify(methodSessionCancel, sessionIDParams{SessionID: s.id})
}

// ReleaseTask forgets the task's session; a turn still running on it is to
// be stopped first, with CancelTask.
func (l *link) ReleaseTask(_ context.Context, taskID int64) {
	l.e.release(taskID)
}

func (l *link) DeliverVerdict(_ context.Context, p agentlink.PermissionRequest, behavior string) bool {
	return l.e.verdict(p, behavior)
}

// Reaches says whether an answer given now goes out on a socket. A link that
// has it says of every answer once the agent's side has it.
func (l *link) Reaches() bool { return l.e.c.reaches() }

func (l *link) SetModel(_ context.Context, acpSessionID, _ /* configID: the session knows its own */, modelID string) bool {
	return l.e.setModel(acpSessionID, modelID)
}

func (l *link) SetEffort(_ context.Context, acpSessionID, _ /* configID: the session knows its own */, effort string) bool {
	return l.e.setEffort(acpSessionID, effort)
}

func (l *link) SetMode(_ context.Context, acpSessionID, modeID string) bool {
	return l.e.setMode(acpSessionID, modeID)
}

// Holds is false for a turn that goes on on another connection: an answer to
// one of its cards is then kept for that one.
func (l *link) Holds(taskID int64) bool { return l.e.q.owns(taskID) && !l.e.leaves(taskID) }

// Replays says whether the task's turn was taken over and is still being
// replayed: a request of it may be yet to arrive, so an answer nobody waits
// for is kept on its card.
func (l *link) Replays(taskID int64) bool {
	s := l.e.busySession(taskID)
	return s != nil && l.e.pastOf(s) != nil
}

// Runs says whether the agent is in the middle of a turn of the task, which
// Holds is also true of one only queued.
func (l *link) Runs(taskID int64) bool { return l.e.busySession(taskID) != nil && !l.e.leaves(taskID) }

func (l *link) Dispatch(taskID int64) (bool, int) {
	if l.e.q.owns(taskID) || l.e.ownsTask(taskID) {
		return true, 0
	}
	if l.e.q.free() {
		return false, 1
	}
	return false, 0
}
