// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teammodel

import "time"

// StartID is the id of the one Start row.
const StartID = 1

// Start is what the add-on's starts have done, in one row, there from its
// first start on: a start that finds none is the first. CaughtUpAt is when
// the last start began, from which the next catches up on the workspace id
// resets a server without Teams linked made.
type Start struct {
	ID         int64 `gorm:"primaryKey;autoIncrement:false"`
	CaughtUpAt time.Time
}

func (Start) TableName() string { return "addon_teams_starts" }
