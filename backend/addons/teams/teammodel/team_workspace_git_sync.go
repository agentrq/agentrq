// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teammodel

import "time"

// TeamWorkspaceGitSync is where a team workspace's skills are pushed: a
// branch of a GitHub repository or GitLab project. Any member sets it; it
// pushes with the connection of UserID, the member who set it last, and
// stops pushing when they leave the team. One per team workspace, deleted
// with the team.
//
// Digest is the fingerprint of what the last push sent, as on a
// WorkspaceGitSync.
type TeamWorkspaceGitSync struct {
	ID              int64 `gorm:"primaryKey;autoIncrement:false"`
	CreatedAt       time.Time
	UpdatedAt       time.Time
	TeamID          int64  `gorm:"index:idx_team_workspace_git_syncs_team_id"`
	TeamWorkspaceID int64  `gorm:"uniqueIndex:uk_team_workspace_git_syncs_team_workspace_id"`
	UserID          int64  `gorm:"index:idx_team_workspace_git_syncs_user_id"`
	Provider        string `gorm:"type:varchar(16)"`
	Repo            string `gorm:"type:varchar(255)"`
	Branch          string `gorm:"type:varchar(100)"`
	Digest          string `gorm:"type:varchar(64)"`
	LastSyncedAt    *time.Time
	LastCommit      string `gorm:"type:varchar(64)"`
	LastURL         string `gorm:"type:varchar(512)"`
	LastError       string `gorm:"type:varchar(512)"`
}
