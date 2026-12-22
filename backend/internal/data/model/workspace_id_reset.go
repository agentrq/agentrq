// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import "time"

// WorkspaceIDReset records that an account's workspace got a new id: an
// add-on that was not there when it happened moves its own rows by it.
// An id is reset at most once, never given again, so OldID keys it.
type WorkspaceIDReset struct {
	OldID   int64     `gorm:"primaryKey;autoIncrement:false"`
	NewID   int64     `gorm:"not null;index:idx_workspace_id_resets_new_id"`
	UserID  int64     `gorm:"not null;index:idx_workspace_id_resets_user_id"`
	ResetAt time.Time `gorm:"not null;index:idx_workspace_id_resets_reset_at"`
}
