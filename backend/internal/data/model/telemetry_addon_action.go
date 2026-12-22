// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

// TelemetryAddOnAction names the add-on action a telemetry row of
// ActionIDAddOn counts, by the row's SubActionID: addon.<add-on>.<action>.
// An id, once given, is never given again, so a row and its roll-ups read
// the same name for good; SubActionIDUnknown is an action not named here.
type TelemetryAddOnAction struct {
	ID   uint8  `gorm:"primaryKey;autoIncrement:false"`
	Name string `gorm:"size:200;not null;uniqueIndex:uk_telemetry_addon_actions_name"`
}

// TableName keeps add-on singular, as core's identifiers name it.
func (TelemetryAddOnAction) TableName() string { return "telemetry_addon_actions" }
