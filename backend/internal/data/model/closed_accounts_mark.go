// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

// ClosedAccountsMark is one row that changes when the add-on that closes
// accounts asks for its list to be read again: every instance on the database
// watches it, so an account opens on all of them in seconds. It names no
// account and keeps no list.
type ClosedAccountsMark struct {
	// ID is 1: there is one mark.
	ID int64 `gorm:"primaryKey;autoIncrement:false"`
	// Mark is any value that differs from the one before.
	Mark int64 `gorm:"not null"`
}

// TableName is the mark's table.
func (ClosedAccountsMark) TableName() string { return "closed_accounts_marks" }
