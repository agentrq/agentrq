// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import "time"

// FlatAttachment says whose a file kept under its bare id is, as the id alone
// does not. It is written once for each such file and never moves to another
// account: UserID 0 is nobody's, and the file is neither read nor deleted.
type FlatAttachment struct {
	ID     string `gorm:"primaryKey;type:varchar(255)"`
	UserID int64  `gorm:"not null;index"`
}

// FlatFile is such a file as storage holds it, for ClaimFlatAttachments.
type FlatFile struct {
	ID    string
	Saved time.Time
}
