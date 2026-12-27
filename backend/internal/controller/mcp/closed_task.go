// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import "context"

// askedQuestion is where the card of a question waited on here is.
type askedQuestion struct{ taskID, cardID int64 }

func (ps *WorkspaceServer) placeQuestion(requestID string, taskID, cardID int64) {
	ps.elicitationsMu.Lock()
	defer ps.elicitationsMu.Unlock()
	if ps.questions == nil {
		ps.questions = make(map[string]askedQuestion)
	}
	ps.questions[requestID] = askedQuestion{taskID, cardID}
}

// questionsWhere is the request ids of the waiting questions that which picks.
func (ps *WorkspaceServer) questionsWhere(which func(askedQuestion) bool) []string {
	ps.elicitationsMu.Lock()
	defer ps.elicitationsMu.Unlock()
	var ids []string
	for id, q := range ps.questions {
		if which(q) {
			ids = append(ids, id)
		}
	}
	return ids
}

// closedWith reports whether a question's card was closed with its task. A task
// that closed before the question was asked has not closed it: the question is
// put to the person as any other. ErrNotFound is a task that is not in this
// workspace: deleted, or only moved.
func (ps *WorkspaceServer) closedWith(ctx context.Context, taskID, cardID int64) (bool, error) {
	if ps.getTask == nil {
		return false, nil // nowhere to read it from
	}
	row, err := ps.taskRow(ctx, taskID)
	if err != nil {
		return false, err
	}
	return isClosed(row) && ps.cardNow(ctx, taskID, cardID).TaskClosed != "", nil
}
