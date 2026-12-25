// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import "time"

// RevokedWorkspace is a supervisor's id, or its fork's, that names no workspace
// any more: it was deleted, merged, or its id reset. Only written: an instance
// on an older version, up beside this one while a server is updated, refuses a
// launch token by this list alone. Not in workspaceIDTables: a reset must not
// move it.
type RevokedWorkspace struct {
	ID        int64     `gorm:"primaryKey;autoIncrement:false"`
	RevokedAt time.Time `gorm:"not null;index"`
}
