// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import "time"

// AccountIDReset records that an account got a new id: root's, which is
// RootAccountID. Tokens minted for OldID are read as NewID's by it, and an
// add-on that was not there when it happened moves its own rows by it. Root
// of a new server has one too, whose OldID was made up and never used.
type AccountIDReset struct {
	OldID   int64     `gorm:"primaryKey;autoIncrement:false"`
	NewID   int64     `gorm:"not null"`
	ResetAt time.Time `gorm:"not null;index:idx_account_id_resets_reset_at"`
}
