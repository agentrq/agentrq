// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import "time"

// OAuthCodeRedemption marks an OAuth authorization code as redeemed: the
// instance that writes the row first is the one that answers with tokens.
type OAuthCodeRedemption struct {
	// CodeID is the code's jti claim.
	CodeID string `gorm:"primaryKey;type:varchar(64)"`
	// RedeemedAt is when: a row is deleted once its code has long expired.
	RedeemedAt time.Time `gorm:"not null;index"`
}

// TableName is the redemptions table.
func (OAuthCodeRedemption) TableName() string { return "oauth_code_redemptions" }
