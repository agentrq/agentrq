// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"slices"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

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

// closedWith reports whether a question's card was closed with its task. The
// card's mark stands once the task is reopened, as another server may have
// closed it unheard here. A task that closed before the question was asked left
// no mark: the question is put to the person as any other. ErrNotFound is a
// task that is not in this workspace: deleted, or only moved.
func (ps *WorkspaceServer) closedWith(ctx context.Context, taskID, cardID int64) (bool, error) {
	if ps.getTask == nil {
		return false, nil // nowhere to read it from
	}
	t, err := ps.getTask(ctx, taskID)
	if err != nil {
		return false, err
	}
	i := slices.IndexFunc(t.Messages, func(m entity.Message) bool { return m.ID == cardID })
	return i >= 0 && cardOf(t.Messages[i]).TaskClosed != "", nil
}
