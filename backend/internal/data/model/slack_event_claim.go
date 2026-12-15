// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import "time"

// SlackEventClaim marks a Slack event as run: Slack redelivers an event it
// got no timely answer for with the same event id, and the instance that
// writes the row first is the one that runs it.
type SlackEventClaim struct {
	// EventID is Slack's event_id, such as Ev0A1B2C3D4.
	EventID string `gorm:"primaryKey;type:varchar(64)"`
	// ClaimedAt is when it was claimed: claims are swept a while later.
	ClaimedAt time.Time `gorm:"not null;index"`
}

// TableName is the claims table.
func (SlackEventClaim) TableName() string { return "slack_event_claims" }
