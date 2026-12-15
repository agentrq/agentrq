// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import "time"

// ClusterStreamCount is one instance's agent streams, in cluster mode: each
// instance writes its own row, and admin stats sum the fresh ones. Not in
// Migrated: the table is created only in cluster mode.
type ClusterStreamCount struct {
	InstanceID string `gorm:"primaryKey;type:varchar(255)"`
	// ByAccount is a JSON object of streams by decimal account key.
	ByAccount string    `gorm:"type:text;not null"`
	UpdatedAt time.Time `gorm:"not null"`
}
