// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import "time"

// WorkspaceGitSync is where a workspace's skills and memory are pushed: a
// branch of a GitHub repository or GitLab project, written with its owner's
// connection. One per workspace, and keyed by the workspace whose skills and
// memory it pushes, a fork's parent for a fork.
//
// Digest is the fingerprint of what the last push sent, so a sync whose
// skills and memory have not changed reads nothing more and pushes nothing.
type WorkspaceGitSync struct {
	ID          int64 `gorm:"primaryKey;autoIncrement:false"`
	CreatedAt   time.Time
	UpdatedAt   time.Time
	UserID      int64 `gorm:"index:idx_workspace_git_syncs_user_id"`
	WorkspaceID int64 `gorm:"uniqueIndex:uk_workspace_git_syncs_workspace_id"`
	// FormerUserID is the account that pushed last, when the workspace has moved
	// to another since: the next push removes the folders named after it. 0 for
	// none.
	FormerUserID int64  `gorm:"not null;default:0"`
	Provider     string `gorm:"type:varchar(16)"`
	Repo         string `gorm:"type:varchar(255)"`
	Branch       string `gorm:"type:varchar(100)"`
	Digest       string `gorm:"type:varchar(64)"`
	LastSyncedAt *time.Time
	LastCommit   string `gorm:"type:varchar(64)"`
	LastURL      string `gorm:"type:varchar(512)"`
	LastError    string `gorm:"type:varchar(512)"`
}
