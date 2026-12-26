// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import "gorm.io/gorm"

// orphanMessageTrigger refuses a message whose task is not there.
const orphanMessageTrigger = `CREATE TRIGGER IF NOT EXISTS messages_need_their_task BEFORE INSERT ON messages
WHEN NOT EXISTS (SELECT 1 FROM tasks WHERE id = NEW.task_id)
BEGIN SELECT RAISE(ABORT, 'FOREIGN KEY constraint failed'); END`

// RefuseOrphanMessages has SQLite refuse a message of a task that is gone, as
// Postgres' foreign key does: one written behind its task's deletion would be
// left for good. A trigger, so writing a message takes no lock and no
// statement more.
func RefuseOrphanMessages(db *gorm.DB) error {
	if db.Name() != "sqlite" {
		return nil
	}
	return db.Exec(orphanMessageTrigger).Error
}

// AllowOrphanMessages takes that guard off for a migration, and
// RefuseOrphanMessages puts it back: SQLite refuses to rebuild a table that a
// trigger names, and the tasks table is named.
func AllowOrphanMessages(db *gorm.DB) error {
	if db.Name() != "sqlite" {
		return nil
	}
	return db.Exec("DROP TRIGGER IF EXISTS messages_need_their_task").Error
}
