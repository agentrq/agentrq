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
	// TeamPanoDoc is a Pano doc as a team lists it, without its markdown.
	TeamPanoDoc          = teamrepo.PanoDoc
	PanoDocShareWithTeam = teamrepo.PanoDocShareWithTeam
	TeamPanoDocRow       = teamrepo.TeamPanoDocRow
	PanoDocOwner         = teamrepo.PanoDocOwner
)

func (r *repository) SetPanoDocShare(ctx context.Context, s model.PanoDocShare, version int64, act model.TeamManagementActivity) (PanoDocShareWithTeam, int64, error) {
	return r.teams.SetPanoDocShare(ctx, s, version, act)
}

func (r *repository) ListPanoDocShares(ctx context.Context, docID, userID int64) ([]PanoDocShareWithTeam, error) {
	return r.teams.ListPanoDocShares(ctx, docID, userID)
}

func (r *repository) DeletePanoDocShare(ctx context.Context, docID, teamID, userID, version int64, act model.TeamManagementActivity) (int64, error) {
	return r.teams.DeletePanoDocShare(ctx, docID, teamID, userID, version, act)
}

func (r *repository) ListTeamPanoDocs(ctx context.Context, teamID int64, now time.Time) ([]TeamPanoDocRow, error) {
	return r.teams.ListTeamPanoDocs(ctx, teamID, now)
}

func (r *repository) PanoDocOwnerInTeam(ctx context.Context, userID, teamID, docID int64) (PanoDocOwner, error) {
	return r.teams.PanoDocOwnerInTeam(ctx, userID, teamID, docID)
}

func (r *repository) SharedPanoDocOwner(ctx context.Context, userID, docID int64) (PanoDocOwner, error) {
	return r.teams.SharedPanoDocOwner(ctx, userID, docID)
}
