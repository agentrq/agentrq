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

	// GitSyncResponse is a workspace's git sync, Enabled false when it has
	// none, and how its last push went.
	GitSyncResponse struct {
		Enabled      bool
		Provider     string
		Repo         string
		Branch       string
		LastSyncedAt *time.Time
		LastCommit   string
		LastURL      string
		LastError    string
	}
)
