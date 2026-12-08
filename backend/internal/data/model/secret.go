// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import "time"

// Secret is a named value an account keeps for its hooks, and later its
// connectors. The value is sealed with the server's token key; only the name
// ever leaves the server.
type Secret struct {
	ID        int64 `gorm:"primaryKey;autoIncrement:false"`
	CreatedAt time.Time
	UpdatedAt time.Time
	UserID    int64  `gorm:"not null;uniqueIndex:uk_secrets_user_id_name,priority:1"`
	Name      string `gorm:"type:varchar(64);not null;uniqueIndex:uk_secrets_user_id_name,priority:2"`
	// Value is "nonce:sealed", AES-256-GCM, as a hook registration's inputs.
	Value string `gorm:"type:text;not null"`
}

// SecretRequest is an agent asking its human for a secret: a single-use link
// to a page where the human types it. The link carries a random token; only
// its SHA-256 is kept, and the row is reached by that.
type SecretRequest struct {
	ID          int64 `gorm:"primaryKey;autoIncrement:false"`
	CreatedAt   time.Time
	TokenHash   string `gorm:"type:char(64);not null;uniqueIndex:uk_secret_requests_token_hash"`
	UserID      int64  `gorm:"not null"`
	WorkspaceID int64  `gorm:"not null"`
	TaskID      int64  `gorm:"not null"`
	Name        string `gorm:"type:varchar(64);not null"`
	Message     string `gorm:"type:text;not null"`
	// ElicitationID is the question the agent is waiting on, answered with
	// the secret's name once it is saved.
	ElicitationID string    `gorm:"type:varchar(32);not null"`
	ExpiresAt     time.Time `gorm:"not null;index:idx_secret_requests_expires_at"`
	// UsedAt is set by the one answer that wins; a used request is gone.
	UsedAt *time.Time
}
