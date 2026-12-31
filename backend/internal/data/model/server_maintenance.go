// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import "time"

// ServerMaintenance is maintenance mode, in one row, so that every server on
// the database follows it, and a copy of the database starts in it.
type ServerMaintenance struct {
	ID int64 `gorm:"primaryKey;autoIncrement:false"`
	// Phase is off, closing (what runs is finished, nothing new begins) or on.
	Phase string `gorm:"type:varchar(10);not null"`
	// Round counts the times it was switched on, so a server that works on
	// one never acts on a later one.
	Round     int64  `gorm:"not null"`
	Message   string `gorm:"type:varchar(1000);not null"`
	EndsAt    *time.Time
	StartedAt *time.Time
	OnAt      *time.Time
	// Release is the release that switched it on, with its tables: no other
	// starts on the database meanwhile, as it would migrate it.
	Release string `gorm:"type:varchar(200);not null"`
}

// TableName names the table with a leading underscore, as the stored
// config's.
func (ServerMaintenance) TableName() string { return "_server_maintenance" }

// ServerMaintenanceInstance is a server that has seen maintenance begin.
type ServerMaintenanceInstance struct {
	ID        string `gorm:"primaryKey;type:varchar(64)"`
	Name      string `gorm:"type:varchar(255);not null"`
	Round     int64  `gorm:"not null"`
	DrainedAt *time.Time
}

// TableName is beside _server_maintenance.
func (ServerMaintenanceInstance) TableName() string { return "_server_maintenance_instances" }
