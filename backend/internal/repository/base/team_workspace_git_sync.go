// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// The rows are the Teams add-on's store's (teamrepo); the repository
// forwards to it.

func (r *repository) GetTeamWorkspaceGitSync(ctx context.Context, userID, teamID, teamWorkspaceID int64) (*model.TeamWorkspaceGitSync, error) {
	return r.teams.GetTeamWorkspaceGitSync(ctx, userID, teamID, teamWorkspaceID)
}

func (r *repository) SaveTeamWorkspaceGitSync(ctx context.Context, row model.TeamWorkspaceGitSync, version int64, act model.TeamManagementActivity) (int64, error) {
	return r.teams.SaveTeamWorkspaceGitSync(ctx, row, version, act)
}

func (r *repository) DeleteTeamWorkspaceGitSync(ctx context.Context, userID, teamID, teamWorkspaceID, version int64, act model.TeamManagementActivity) (int64, error) {
	return r.teams.DeleteTeamWorkspaceGitSync(ctx, userID, teamID, teamWorkspaceID, version, act)
}

func (r *repository) ListTeamWorkspaceGitSyncs(ctx context.Context, userID int64) ([]model.TeamWorkspaceGitSync, error) {
	return r.teams.ListTeamWorkspaceGitSyncs(ctx, userID)
}

func (r *repository) ListTeamSharedWorkspaces(ctx context.Context, userID int64) ([]int64, error) {
	return r.teams.ListTeamSharedWorkspaces(ctx, userID)
}

func (r *repository) ListFailedTeamGitSyncAccounts(ctx context.Context) ([]int64, error) {
	return r.teams.ListFailedTeamGitSyncAccounts(ctx)
}

func (r *repository) HasFailedTeamGitSync(ctx context.Context, userID int64) (bool, error) {
	return r.teams.HasFailedTeamGitSync(ctx, userID)
}

func (r *repository) RecordTeamWorkspaceGitSync(ctx context.Context, row model.TeamWorkspaceGitSync) error {
	return r.teams.RecordTeamWorkspaceGitSync(ctx, row)
}
