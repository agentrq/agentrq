// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import "time"

type (
	// GitSyncRequest names a workspace whose git sync is read, run or
	// stopped.
	GitSyncRequest struct {
		WorkspaceID int64
		UserID      string
		// Repositories asks a read for the repositories a sync can push to.
		Repositories bool
	}

	// SaveGitSyncRequest sets where a workspace's skills and memory are
	// pushed: a branch of a GitHub repository or GitLab project.
	SaveGitSyncRequest struct {
		WorkspaceID int64
		UserID      string
		Provider    string
		Repo        string
		Branch      string
	}

	// TeamGitSyncRequest names a team workspace whose git sync a member
	// reads, or stops from the team's Version.
	TeamGitSyncRequest struct {
		UserID          int64
		TeamID          int64
		TeamWorkspaceID int64
		Version         int64
		// Repositories asks a read for the repositories a sync can push to.
		Repositories bool
	}

	// SaveTeamGitSyncRequest sets, from the team's Version, where a team
	// workspace's skills are pushed, with the member's own connection.
	SaveTeamGitSyncRequest struct {
		TeamGitSyncRequest
		Provider string
		Repo     string
		Branch   string
	}

	// GitSyncResponse is a workspace's or team workspace's git sync,
	// Enabled false when it has none, and how its last push went. Version
	// is the team's after a team workspace's is saved.
	GitSyncResponse struct {
		Version      int64
		Enabled      bool
		Provider     string
		Repo         string
		Branch       string
		LastSyncedAt *time.Time
		LastCommit   string
		LastURL      string
		LastError    string
		// Repositories, when a read asked for them, are those the reader's
		// connections can push to.
		Repositories []GitRepository
	}

	// GitRepository is a GitHub repository or GitLab project a sync can
	// push to.
	GitRepository struct {
		Provider string
		Repo     string
	}
)
