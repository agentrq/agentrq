// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"encoding/json"
	"errors"
	"slices"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// A completed or rejected task stays so until a person reopens it: it is not
// approved or rejected again, and nothing of it waits for an answer. Nor does
// anything of a task moved to another workspace: what waited was asked by the
// agent of the one it left.

// TaskClosedError refuses a decision on a task that is completed or rejected
// already.
type TaskClosedError struct{ Status string }

func (e *TaskClosedError) Error() string { return "the task is already " + e.Status }

func isFinished(status string) bool { return slices.Contains(finishedStatuses, status) }

// notClosedByAnother refuses a write to a task that is closed, unless the last
// close of it was workspaceID's own.
func notClosedByAnother(workspaceID int64) func(*gorm.DB, model.Task) error {
	return func(tx *gorm.DB, t model.Task) error {
		if !isFinished(t.Status) {
			return nil
		}
		var last model.TaskStateTransition
		err := tx.Select("by_workspace_id").Where("task_id = ? AND to_state IN ?", t.ID, []model.TaskState{model.TaskStateCompleted, model.TaskStateRejected}).
			Order("id DESC").Take(&last).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err == nil && last.ByWorkspaceID != workspaceID {
			err = &TaskClosedError{Status: t.Status}
		}
		return err
	}
}

func stillOpen(_ *gorm.DB, t model.Task) error {
	if isFinished(t.Status) {
		return &TaskClosedError{Status: t.Status}
	}
	return nil
}

// A card waits while it is pending, and while it holds an allow, or an answer,
// that its agent is yet to take.
const (
	pgWaitingCard = "((metadata->>'type' = 'permission_request' AND (metadata->>'status' = 'pending'" +
		" OR (metadata->>'heldForAgent' = 'true' AND metadata->>'status' IN ('allow', 'allow_always'))))" +
		" OR (metadata->>'type' = 'elicitation_request' AND (metadata->>'status' = 'pending'" +
		" OR (metadata->>'heldForAgent' = 'true' AND metadata->>'status' = 'accept'))))"
	sqliteWaitingCard = "json_valid(metadata) AND ((json_extract(metadata, '$.type') = 'permission_request' AND (json_extract(metadata, '$.status') = 'pending'" +
		" OR (json_extract(metadata, '$.heldForAgent') = 1 AND json_extract(metadata, '$.status') IN ('allow', 'allow_always'))))" +
		" OR (json_extract(metadata, '$.type') = 'elicitation_request' AND (json_extract(metadata, '$.status') = 'pending'" +
		" OR (json_extract(metadata, '$.heldForAgent') = 1 AND json_extract(metadata, '$.status') = 'accept'))))"
)

func waitingCardClause(tx *gorm.DB) string {
	if tx.Dialector.Name() == "postgres" {
		return pgWaitingCard
	}
	return sqliteWaitingCard
}

// cardMovedAway is what a card says closed it when its task was moved.
const cardMovedAway = "moved"

// stopWaiting ends what of a task waits as the task is moved away, in the
// move's transaction: its cards, whose ids it returns, and the tool calls that
// say they wait for the person, whichever server asked.
func stopWaiting(tx *gorm.DB, taskID int64) ([]int64, error) {
	closed, err := closeWaitingCards(tx, taskID, cardMovedAway)
	if err != nil {
		return nil, err
	}
	return closed, tx.Model(&model.ToolCall{}).Where("task_id = ? AND status = ?", taskID, "pending").
		Update("status", "cancelled").Error
}

// closeWaitingCards turns the cards of a task that still wait into refused or
// cancelled ones, marked with why, and returns their ids: why is the status
// that finished the task, or cardMovedAway. It runs in the transaction that
// makes that change, so that nothing reads the change and a card as waiting.
func closeWaitingCards(tx *gorm.DB, taskID int64, why string) ([]int64, error) {
	var cards []model.Message
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id", "metadata").
		Where("task_id = ?", taskID).Where(waitingCardClause(tx)).Order("id").Find(&cards).Error; err != nil {
		return nil, err
	}
	var closed []int64
	for _, card := range cards {
		var metadata map[string]any
		if err := json.Unmarshal(card.Metadata, &metadata); err != nil {
			return nil, err
		}
		metadata["status"], metadata["taskClosed"] = "deny", why
		switch {
		case metadata["type"] == "elicitation_request":
			metadata["status"] = "cancel"
		case why == cardMovedAway:
			metadata["status"] = "cancelled"
		}
		b, err := json.Marshal(metadata)
		if err != nil {
			return nil, err
		}
		if err := tx.Model(&model.Message{}).Where("id = ?", card.ID).Update("metadata", datatypes.JSON(b)).Error; err != nil {
			return nil, err
		}
		closed = append(closed, card.ID)
	}
	return closed, nil
}
