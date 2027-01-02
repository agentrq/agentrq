// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import "time"

// MergedWorkspace is a workspace that an account's move merged into another
// one of its name: what was where before, and where the links to OtherID lead.
// It is kept as long as the workspace that took it in.
type MergedWorkspace struct {
	// OtherID is the one taken in, and WorkspaceID the one that did.
	OtherID     int64 `gorm:"primaryKey;autoIncrement:false"`
	WorkspaceID int64 `gorm:"not null;index"`
	UserID      int64 `gorm:"not null;index"`
	// FromUserID is the account that was moved, and Following whether rows
	// that name OtherID are still to follow that move.
	FromUserID int64     `gorm:"not null;index"`
	Following  bool      `gorm:"not null;default:false"`
	MergedAt   time.Time `gorm:"not null"`
	Name       string    `gorm:"type:varchar(128)"`
	// Description is what WorkspaceID had, OtherDescription what OtherID had.
	Description      string `gorm:"type:text"`
	OtherDescription string `gorm:"type:text"`
	// Taken is a MergedContents as JSON.
	Taken string `gorm:"type:text"`
}

// MergedContents is what came of OtherID; all else was in WorkspaceID.
type MergedContents struct {
	// Tasks are its tasks and schedules, and EndedSchedules those of them that
	// the other had exactly alike. Ids are the API's.
	Tasks          []string `json:"tasks"`
	EndedSchedules []string `json:"endedSchedules"`
	// Skills are those that got another name.
	Skills   []MergedName `json:"skills"`
	Memories []MergedName `json:"memories"`
}

// MergedName is a skill or a memory and the name it has now, which is memory.md
// for an index that was written into the other's.
type MergedName struct {
	From string `json:"from"`
	To   string `json:"to"`
}
