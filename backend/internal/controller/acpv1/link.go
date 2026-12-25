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

func (l *link) DeliverTask(_ context.Context, taskID int64, content string, attachments ...agentlink.Attachment) {
	l.e.q.deliver(taskID, content, attachments...)
}

// CancelTask is Stop: anything queued for the task is skipped, and a running
// turn is told to stop, which ends it with the cancelled note.
func (l *link) CancelTask(_ context.Context, taskID int64) bool {
	had := l.e.q.cancel(taskID)
	if s := l.e.busySession(taskID); s != nil {
		_ = l.e.peer.notify(methodSessionCancel, sessionIDParams{SessionID: s.id})
		l.e.settlePermissions(s.id)
		l.e.settleAfterCancel(s)
		had = true
	}
	return had
}

// ReleaseTask forgets the task's session; a turn still running on it is to
// be stopped first, with CancelTask.
func (l *link) ReleaseTask(_ context.Context, taskID int64) {
	l.e.release(taskID)
}

func (l *link) DeliverVerdict(_ context.Context, requestID, behavior string) bool {
	return l.e.verdict(requestID, behavior)
}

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

func (l *link) Dispatch(taskID int64) (bool, int) {
	if l.e.q.owns(taskID) || l.e.ownsTask(taskID) {
		return true, 0
	}
	if l.e.q.free() {
		return false, 1
	}
	return false, 0
}
