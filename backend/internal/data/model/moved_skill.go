// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

// MovedSkill is a skill that came with an account's move, until its files name
// the skills that came too as they are called now. All rows of an account go
// together, once the last file is done.
type MovedSkill struct {
	SkillID int64 `gorm:"primaryKey;autoIncrement:false"`
	// UserID is the account it came to.
	UserID int64  `gorm:"not null;index"`
	Name   string `gorm:"type:varchar(64);not null"`
	// FormerName is what it was called before; "" for one that kept its name.
	FormerName string `gorm:"type:varchar(64);not null"`
	// DoneFileID is the last of its files that is done, in the order of ids.
	DoneFileID int64 `gorm:"not null;default:0"`
}
