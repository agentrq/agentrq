// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"time"

	"github.com/agentrq/agentrq/backend/addons/teams/teamrepo"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// The rows are the Teams add-on's store's (teamrepo); the repository
// forwards to it.

type (
	TeamReader = teamrepo.TeamReader
)

func (r *repository) TeamWorkspaceInfo(ctx context.Context, workspaceID int64) (TeamWorkspaceRow, error) {
	return r.teams.TeamWorkspaceInfo(ctx, workspaceID)
}

func (r *repository) ListTeamPeerWorkspaces(ctx context.Context, workspaceID int64) ([]TeamWorkspacePeer, error) {
	return r.teams.ListTeamPeerWorkspaces(ctx, workspaceID)
}

func (r *repository) ListTeamReaders(ctx context.Context, workspaceID int64) ([]TeamReader, error) {
	return r.teams.ListTeamReaders(ctx, workspaceID)
}

func (r *repository) ListMemoryExclusions(ctx context.Context, userID, workspaceID int64) ([]int64, error) {
	return r.teams.ListMemoryExclusions(ctx, userID, workspaceID)
}

func (r *repository) ExcludeTeammateMemory(ctx context.Context, e model.MemoryExclusion) error {
	return r.teams.ExcludeTeammateMemory(ctx, e)
}

func (r *repository) IncludeTeammateMemory(ctx context.Context, userID, workspaceID, teammateID int64) error {
	return r.teams.IncludeTeammateMemory(ctx, userID, workspaceID, teammateID)
}

func (r *repository) MemoryUpdates(ctx context.Context, workspaceIDs []int64) (map[int64]time.Time, error) {
	return r.teams.MemoryUpdates(ctx, workspaceIDs)
}
