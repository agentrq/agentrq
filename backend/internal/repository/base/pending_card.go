// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/card"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"gorm.io/gorm"
)

// A message that is a card still waiting for a person, data/card's rule in
// SQL; pendingCardArgs are its values. It starts with the pending request's
// condition, word for word as idx_messages_pending has it, so that the
// database reads the pending messages only, not every message.
const (
	pgPendingCard = pgPendingRequest + " AND (metadata->>'type' = 'permission_request'" +
		" OR (metadata->>'type' = 'elicitation_request' AND (metadata->>'expiresAt' > ?" +
		" OR (metadata->>'expiresAt' IS NULL AND created_at > ?))))"
	sqlitePendingCard = sqlitePendingRequest + " AND (json_extract(metadata, '$.type') = 'permission_request'" +
		" OR (json_extract(metadata, '$.type') = 'elicitation_request' AND (json_extract(metadata, '$.expiresAt') > ?" +
		" OR (json_extract(metadata, '$.expiresAt') IS NULL AND created_at > ?))))"

	// The tasks holding such a card; whether one is still open is for the
	// statement around it to ask.
	pgTasksWithPendingCard     = "id IN (SELECT task_id FROM messages WHERE " + pgPendingCard + ")"
	sqliteTasksWithPendingCard = "id IN (SELECT task_id FROM messages WHERE " + sqlitePendingCard + ")"

	// The messages a task list carries: a task's newest and its waiting cards.
	pgLastOrPendingCard     = "id = (SELECT MAX(id) FROM messages m2 WHERE m2.task_id = messages.task_id) OR (" + pgPendingCard + ")"
	sqliteLastOrPendingCard = "id = (SELECT MAX(id) FROM messages m2 WHERE m2.task_id = messages.task_id) OR (" + sqlitePendingCard + ")"

	pendingIndex             = "idx_messages_pending"
	createPendingIndex       = "CREATE INDEX IF NOT EXISTS " + pendingIndex + " ON messages (task_id) WHERE "
	pgCreatePendingIndex     = createPendingIndex + pgPendingRequest
	sqliteCreatePendingIndex = createPendingIndex + sqlitePendingRequest
)

// pendingCardArgs are the values of a pending card's condition at now.
func pendingCardArgs(now time.Time) []any {
	return []any{now.UTC().Format(time.RFC3339), now.Add(-card.MaxWait)}
}

// tasksWithPendingCard keeps the tasks holding a card that waits.
func tasksWithPendingCard(q *gorm.DB) *gorm.DB {
	return q.Where(tasksWithPendingCardClause(q), pendingCardArgs(time.Now())...)
}

func tasksWithPendingCardClause(db *gorm.DB) string {
	if db.Dialector.Name() == "postgres" {
		return pgTasksWithPendingCard
	}
	return sqliteTasksWithPendingCard
}

// lastOrPendingCardClause keeps of each thread its newest message and its
// waiting cards; its values are pendingCardArgs'.
func lastOrPendingCardClause(db *gorm.DB) string {
	if db.Dialector.Name() == "postgres" {
		return pgLastOrPendingCard
	}
	return sqliteLastOrPendingCard
}

// MakePendingIndex indexes the pending messages by task: the cards waiting
// are a handful of all messages. It is made here because a model's tag cannot
// word the condition for each database.
func MakePendingIndex(db *gorm.DB) error {
	// A start with nothing to change runs no statement on the table.
	if db.Migrator().HasIndex(&model.Message{}, pendingIndex) {
		return nil
	}
	if db.Dialector.Name() == "postgres" {
		return db.Exec(pgCreatePendingIndex).Error
	}
	return db.Exec(sqliteCreatePendingIndex).Error
}
