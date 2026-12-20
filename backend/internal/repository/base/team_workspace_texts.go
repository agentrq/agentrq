// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"

	"github.com/agentrq/agentrq/backend/addons/teams/teamrepo"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// The rows are the Teams add-on's store's (teamrepo); the repository
// forwards to it.

type (
	TeamWorkspaceTexts = teamrepo.TeamWorkspaceTexts
)

func (r *repository) ListWorkspaceTeamTexts(ctx context.Context, workspaceID int64) ([]TeamWorkspaceTexts, error) {
	return r.teams.ListWorkspaceTeamTexts(ctx, workspaceID)
}

func (r *repository) GetTeamWorkspace(ctx context.Context, userID, teamID, teamWorkspaceID int64) (model.TeamWorkspace, error) {
	return r.teams.GetTeamWorkspace(ctx, userID, teamID, teamWorkspaceID)
}

func (r *repository) SetTeamWorkspaceTexts(ctx context.Context, tw model.TeamWorkspace, userID, version, fromWorkspaceID int64, act model.TeamManagementActivity) (model.TeamWorkspace, int64, error) {
	return r.teams.SetTeamWorkspaceTexts(ctx, tw, userID, version, fromWorkspaceID, act)
}
