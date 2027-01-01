// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

// MovedWorkspace is what a workspace's move to another account leaves to do
// outside the database.
type MovedWorkspace struct {
	// WorkspaceIDs are the workspaces that moved: the one asked for, then its
	// forks.
	WorkspaceIDs []int64
	// SlackLinks are the Slack links they had, each with its token.
	SlackLinks []SlackWorkspaceLink
}
