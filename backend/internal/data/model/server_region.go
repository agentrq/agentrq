// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

// ServerRegion is the region this server last ran as, in one row: its
// accounts belong to it, so it can't change under them.
type ServerRegion struct {
	ID       int64  `gorm:"primaryKey;autoIncrement:false"`
	RegionID string `gorm:"type:varchar(20);not null"`
}

// TableName names the table with a leading underscore, as the stored
// config's.
func (ServerRegion) TableName() string { return "_server_regions" }
