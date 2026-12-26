// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import "time"

// AppConfigurationHistory is a whole config as it was before an admin
// replaced it. The config in use is always the version after the newest row.
type AppConfigurationHistory struct {
	// Version counts from 1, the config in use when the first row is written.
	Version int64 `gorm:"primaryKey;autoIncrement"`
	// Val is every AppConfiguration row, as a JSON object by ConfigKey. Its
	// contents are encrypted already, as the rows are.
	Val            []byte    `gorm:"not null"`
	OverriddenAt   time.Time `gorm:"not null"`
	OverriddenBy   int64     `gorm:"not null"`
	OverrideReason string    `gorm:"type:varchar(255);not null"`
}

// AppConfigurationHistoryBlock is one block in AppConfigurationHistory.Val,
// by its key: the row it was, encrypted.
type AppConfigurationHistoryBlock struct {
	Val   string `json:"val"`
	Nonce string `json:"nonce"`
}

// TableName names the table beside _app_configurations.
func (AppConfigurationHistory) TableName() string { return "_app_configuration_histories" }
