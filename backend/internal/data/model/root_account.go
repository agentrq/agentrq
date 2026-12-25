// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import "time"

// RootAccount records when root's account was made, its one row's id
// rootaccount.ID. It is all the server keeps of root where no users table has
// its row, and what names it where servers meet (crud.AccountName).
type RootAccount struct {
	ID        int64     `gorm:"primaryKey;autoIncrement:false"`
	CreatedAt time.Time `gorm:"not null"`
}
