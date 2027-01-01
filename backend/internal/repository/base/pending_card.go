// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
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
		" OR (metadata->>'type' = 'elicitation_request' AND CASE" +
		" WHEN metadata->>'expiresAt' ~ '^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$'" +
		" THEN metadata->>'expiresAt' > ? ELSE created_at > ? END))"
	// SQLite holds a time as text with its own zone's offset: julianday reads
	// the instant.
	sqlitePendingCard = sqlitePendingRequest + " AND (json_extract(metadata, '$.type') = 'permission_request'" +
		" OR (json_extract(metadata, '$.type') = 'elicitation_request' AND CASE" +
		" WHEN json_extract(metadata, '$.expiresAt') GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]T[0-9][0-9]:[0-9][0-9]:[0-9][0-9]Z'" +
		" THEN json_extract(metadata, '$.expiresAt') > ? ELSE julianday(created_at) > julianday(?) END))"

	// The tasks holding such a card; whether one is still open is for the
	// statement around it to ask.
	pgTasksWithPendingCard     = "id IN (SELECT task_id FROM messages WHERE " + pgPendingCard + ")"
	sqliteTasksWithPendingCard = "id IN (SELECT task_id FROM messages WHERE " + sqlitePendingCard + ")"

	// The messages a task list carries: a task's newest and its waiting cards.
	pgLastOrPendingCard     = "id = (SELECT MAX(id) FROM messages m2 WHERE m2.task_id = messages.task_id) OR (" + pgPendingCard + ")"
	sqliteLastOrPendingCard = "id = (SELECT MAX(id) FROM messages m2 WHERE m2.task_id = messages.task_id) OR (" + sqlitePendingCard + ")"

	pendingIndex             = "idx_messages_pending"
	sqliteCreatePendingIndex = "CREATE INDEX IF NOT EXISTS " + pendingIndex + " ON messages (task_id) WHERE " + sqlitePendingRequest
	// CONCURRENTLY: a server still answering beside this one goes on writing
	// messages while the index is built.
	pgCreatePendingIndex = "CREATE INDEX CONCURRENTLY " + pendingIndex + " ON messages (task_id) WHERE " + pgPendingRequest
	pgDropPendingIndex   = "DROP INDEX CONCURRENTLY IF EXISTS " + pendingIndex
	pgPendingIndexValid  = "SELECT indisvalid FROM pg_index WHERE indexrelid = to_regclass(?)"

	// pendingIndexLockKey is held by the instance building the index.
	pendingIndexLockKey = int64(0x6167727170656e64)
)

// pendingCardArgs are the values of a pending card's condition at now.
func pendingCardArgs(now time.Time) []any {
	return []any{now.UTC().Format(card.DeadlineLayout), now.Add(-card.MaxWait)}
}

// tasksWithPendingCard keeps the tasks holding a card that waits at now.
func tasksWithPendingCard(q *gorm.DB, now time.Time) *gorm.DB {
	return q.Where(tasksWithPendingCardClause(q), pendingCardArgs(now)...)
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
// word the condition for each database. It runs outside the migration lock:
// Postgres builds it once every older statement has ended, and one of those
// may be another instance waiting for that lock.
func MakePendingIndex(db *gorm.DB) error {
	if db.Dialector.Name() == "postgres" {
		return makePendingIndexOnline(db)
	}
	// A start with nothing to change runs no statement on the table.
	if db.Migrator().HasIndex(&model.Message{}, pendingIndex) {
		return nil
	}
	return db.Exec(sqliteCreatePendingIndex).Error
}

// makePendingIndexOnline builds the index from one instance at a time; the
// others start without waiting for it. An interrupted build leaves an invalid
// index, which answers no query and is made again.
func makePendingIndexOnline(db *gorm.DB) error {
	return db.Connection(func(pinned *gorm.DB) error {
		conn := pinned.Session(&gorm.Session{NewDB: true})
		var mine bool
		if err := conn.Raw("SELECT pg_try_advisory_lock(?)", pendingIndexLockKey).Scan(&mine).Error; err != nil || !mine {
			return err
		}
		defer conn.WithContext(context.WithoutCancel(conn.Statement.Context)).Exec("SELECT pg_advisory_unlock(?)", pendingIndexLockKey)
		var valid []bool
		if err := conn.Raw(pgPendingIndexValid, pendingIndex).Scan(&valid).Error; err != nil {
			return err
		}
		if len(valid) > 0 {
			if valid[0] {
				return nil
			}
			if err := conn.Exec(pgDropPendingIndex).Error; err != nil {
				return err
			}
		}
		return conn.Exec(pgCreatePendingIndex).Error
	})
}
