// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import "time"

type (
	// SaveGitSyncRequest is where a workspace's skills and memory are
	// pushed. An empty branch is "agentrq".
	SaveGitSyncRequest struct {
		Provider string `json:"provider"`
		Repo     string `json:"repo"`
		Branch   string `json:"branch"`
	}

	// SaveTeamGitSyncRequest is where a team workspace's skills are pushed,
	// from the team's version.
	SaveTeamGitSyncRequest struct {
		Version  int64  `json:"version"`
		Provider string `json:"provider"`
		Repo     string `json:"repo"`
		Branch   string `json:"branch"`
	}

	// GitSyncResponse is a workspace's or team workspace's git sync, and how
	// its last push went; after a team workspace's is saved, the team's
	// version.
	GitSyncResponse struct {
		Version      int64      `json:"version,omitempty"`
		Enabled      bool       `json:"enabled"`
		Provider     string     `json:"provider,omitempty"`
		Repo         string     `json:"repo,omitempty"`
		Branch       string     `json:"branch,omitempty"`
		LastSyncedAt *time.Time `json:"lastSyncedAt,omitempty"`
		LastCommit   string     `json:"lastCommit,omitempty"`
		LastURL      string     `json:"lastUrl,omitempty"`
		LastError    string     `json:"lastError,omitempty"`
		// Repositories are there when the read asked for them with
		// ?repositories=true.
		Repositories []GitRepository `json:"repositories,omitempty"`
	}

	// GitRepository is a GitHub repository or GitLab project the reader's
	// connections can push to.
	GitRepository struct {
		Provider string `json:"provider"`
		Repo     string `json:"repo"`
	}
)
