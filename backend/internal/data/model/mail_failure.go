// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import "time"

// MailFailure is the one row kept while the server's emails fail to go out:
// the next one that goes out removes it.
type MailFailure struct {
	ID int64 `gorm:"primaryKey;autoIncrement:false"`
	// Since is the first failure after the last email that went out.
	Since  time.Time `gorm:"not null"`
	LastAt time.Time `gorm:"not null"`
	// Reason is the latest failure, its addresses blanked.
	Reason string `gorm:"type:text;not null"`
}

// TableName names the table with a leading underscore, as the stored
// config's.
func (MailFailure) TableName() string { return "_app_mail_failures" }
