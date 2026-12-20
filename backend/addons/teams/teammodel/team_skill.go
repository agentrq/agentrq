// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teammodel

import "time"

// TeamSkill is a team workspace's skill: it belongs to no person, so it
// outlives any member. Its name is unique in its team workspace. The server
// held these in its own skills table, with the team workspace's id there
// too; the handover at start moves them here with their ids, so the
// choices (TeamSkillChoice) still point at them.
type TeamSkill struct {
	ID              int64 `gorm:"primaryKey;autoIncrement:false"`
	CreatedAt       time.Time
	UpdatedAt       time.Time
	TeamWorkspaceID int64  `gorm:"not null;index:idx_addon_teams_skills_team_workspace_id;uniqueIndex:uk_addon_teams_skills_team_workspace_id_name,priority:1"`
	Name            string `gorm:"type:varchar(64);uniqueIndex:uk_addon_teams_skills_team_workspace_id_name,priority:2"`
	Description     string `gorm:"type:varchar(1024)"`
	SourceType      string `gorm:"type:varchar(16)"`
	SourceRepo      string `gorm:"type:varchar(255)"`
	SourceRef       string `gorm:"type:varchar(255)"`
	SourceCommit    string `gorm:"type:varchar(40)"`
	SourcePath      string `gorm:"type:varchar(255)"`
	LocallyModified bool
	FileCount       int
	TotalBytes      int
}

// TeamSkillFile is one file of a team skill. Its content is in the skill
// files' store, under StorageID.
type TeamSkillFile struct {
	ID        int64 `gorm:"primaryKey;autoIncrement:false"`
	CreatedAt time.Time
	UpdatedAt time.Time
	SkillID   int64  `gorm:"index:idx_addon_teams_skill_files_skill_id;uniqueIndex:uk_addon_teams_skill_files_skill_id_path,priority:1"`
	Path      string `gorm:"type:varchar(255);uniqueIndex:uk_addon_teams_skill_files_skill_id_path,priority:2"`
	SizeBytes int
	SHA256    string `gorm:"type:varchar(64)"`
	StorageID string `gorm:"type:varchar(64)"`
	// Version counts the file's writes, from 1. A write names the version it
	// read, as teammates write the same files.
	Version int64 `gorm:"not null;default:1"`
}

func (TeamSkill) TableName() string     { return "addon_teams_skills" }
func (TeamSkillFile) TableName() string { return "addon_teams_skill_files" }
