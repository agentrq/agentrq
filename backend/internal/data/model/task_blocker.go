// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import "time"

// TaskBlocker is one link between two tasks of an account: TaskID waits until
// BlockerID is completed.
type TaskBlocker struct {
	TaskID    int64 `gorm:"primaryKey;autoIncrement:false"`
	BlockerID int64 `gorm:"primaryKey;autoIncrement:false;index:idx_task_blockers_blocker_id"`
	UserID    int64 `gorm:"not null;index:idx_task_blockers_user_id"`
	CreatedAt time.Time
}
