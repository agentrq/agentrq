// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"slices"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// askedQuestion is where the card of a question waited on here is.
type askedQuestion struct {
	taskID, cardID int64
	link           string // the native agent's that asked, "" for none
}

func (ps *WorkspaceServer) placeQuestion(requestID string, q askedQuestion) {
	ps.elicitationsMu.Lock()
	defer ps.elicitationsMu.Unlock()
	if ps.questions == nil {
		ps.questions = make(map[string]askedQuestion)
	}
	ps.questions[requestID] = q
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

// closedWith is the status that closed a question's card with its task, or "".
// The card's mark stands once the task is reopened, as another server may have
// closed it unheard here. A task that closed before the question was asked left
// no mark: the question is put to the person as any other. ErrNotFound is a
// task that is not in this workspace: deleted, or only moved.
func (ps *WorkspaceServer) closedWith(ctx context.Context, taskID, cardID int64) (string, error) {
	if ps.getTask == nil {
		return "", nil // nowhere to read it from
	}
	t, err := ps.getTask(ctx, taskID)
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(t.Messages, func(m entity.Message) bool { return m.ID == cardID })
	if i < 0 {
		return "", nil
	}
	return cardOf(t.Messages[i]).TaskClosed, nil
}

// endQuestion answers a waiting question "cancel", saying how its task ended.
func (ps *WorkspaceServer) endQuestion(requestID, how string) {
	ps.elicitationsMu.Lock()
	ch := ps.elicitations[requestID]
	ps.elicitationsMu.Unlock()
	select {
	case ch <- cancelledWith(how):
	default: // answered or given up meanwhile
	}
}

// closedAtWrite writes update to a question's card and returns how its task
// ended, or "". The write tells, not a read: a moved task is not found in this
// workspace, but its card can be written. One that failed is read after all,
// and what cannot be read counts as closed: an "allow" would run a site's tool.
func (ps *WorkspaceServer) closedAtWrite(ctx context.Context, taskID, cardID int64, update map[string]any) string {
	err := ps.patchMessage(ctx, taskID, cardID, update)
	var closed *entity.TaskClosedError
	switch {
	case err == nil:
		return ""
	case errors.As(err, &closed):
		return closed.Status
	case errors.Is(err, entity.ErrNotFound):
		return "deleted"
	}
	how, err := ps.closedWith(ctx, taskID, cardID)
	if err != nil {
		return "closed"
	}
	return how
}
