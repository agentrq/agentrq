// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"encoding/json"
	"slices"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// A completed or rejected task stays so until a person reopens it: it is not
// approved or rejected again, and nothing of it waits for an answer.

// TaskClosedError refuses a decision on a task that is completed or rejected
// already.
type TaskClosedError struct{ Status string }

func (e *TaskClosedError) Error() string { return "the task is already " + e.Status }

func isFinished(status string) bool { return slices.Contains(finishedStatuses, status) }

func stillOpen(t model.Task) error {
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

// closeWaitingCards turns the cards of a task that still wait into refused
// permissions and cancelled questions, marked with the status that closed
// them, and returns their ids. It runs in the transaction that closes the task, so that nothing
// reads the task as closed and a card of it as waiting.
func closeWaitingCards(tx *gorm.DB, taskID int64, status string) ([]int64, error) {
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
		metadata["status"], metadata["taskClosed"] = "deny", status
		if metadata["type"] == "elicitation_request" {
			metadata["status"] = "cancel"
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
