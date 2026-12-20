// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamrepo

import (
	"context"
	"errors"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
)

// GetTeamWorkspaceGitSync is a team workspace's git sync, for a member of
// its team: nil when it has none, addon.ErrNotFound for anyone else.
func (r *Repo) GetTeamWorkspaceGitSync(ctx context.Context, userID, teamID, teamWorkspaceID int64) (*teammodel.TeamWorkspaceGitSync, error) {
	if _, err := MemberTeamWorkspace(r.conn(ctx), userID, teamID, teamWorkspaceID); err != nil {
		return nil, err
	}
	row, err := first[teammodel.TeamWorkspaceGitSync](r.conn(ctx).Where("team_workspace_id = ?", teamWorkspaceID))
	if errors.Is(err, addon.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// SaveTeamWorkspaceGitSync is row.UserID, a Member, from the team's
// version, making row the team workspace's git sync in place of any it had,
// pushed with their connection from now on; the last push is forgotten, so
// a new target is pushed whole. It returns the team's new version.
func (r *Repo) SaveTeamWorkspaceGitSync(ctx context.Context, row teammodel.TeamWorkspaceGitSync, version int64, act teammodel.TeamManagementActivity) (int64, error) {
	var next int64
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		if next, err = ChangeTeam(tx, row.TeamID, row.UserID, version, act.CreatedAt); err != nil {
			return err
		}
		tw, err := MemberTeamWorkspace(tx, row.UserID, row.TeamID, row.TeamWorkspaceID)
		if err != nil {
			return err
		}
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "team_workspace_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"updated_at", "user_id", "provider", "repo", "branch", "digest", "last_synced_at", "last_commit", "last_url", "last_error"}),
		}).Create(&row).Error; err != nil {
			return err
		}
		return recordTeamGitSync(tx, act, row.TeamID, row.UserID, tw.Name, row.Provider, row.Repo, row.Branch)
	})
	return next, err
}

// DeleteTeamWorkspaceGitSync is a Member, from the team's version, stopping
// a team workspace's git sync, and returns the team's new version;
// addon.ErrNotFound when it has none.
func (r *Repo) DeleteTeamWorkspaceGitSync(ctx context.Context, userID, teamID, teamWorkspaceID, version int64, act teammodel.TeamManagementActivity) (int64, error) {
	var next int64
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		if next, err = ChangeTeam(tx, teamID, userID, version, act.CreatedAt); err != nil {
			return err
		}
		tw, err := MemberTeamWorkspace(tx, userID, teamID, teamWorkspaceID)
		if err != nil {
			return err
		}
		res := tx.Where("team_workspace_id = ?", teamWorkspaceID).Delete(&teammodel.TeamWorkspaceGitSync{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return addon.ErrNotFound
		}
		return recordTeamGitSync(tx, act, teamID, userID, tw.Name, "", "", "")
	})
	return next, err
}

// recordTeamGitSync records a team workspace's git sync set, or stopped
// when repo is empty, so the team sees who sends its skills where.
func recordTeamGitSync(tx *gorm.DB, act teammodel.TeamManagementActivity, teamID, userID int64, name, provider, repo, branch string) error {
	act.TeamID, act.ActorUserID, act.Action, act.TargetWorkspaceID = teamID, userID, teammodel.TeamActivityTeamWorkspaceGitSync, nil
	act.Details = TeamActivityDetails(map[string]string{"name": name, "provider": provider, "repo": repo, "branch": branch})
	return Record(tx, act)
}

// ListTeamWorkspaceGitSyncs is the git syncs of the team workspaces of the
// teams the account is in: those a change of its team skills can reach.
func (r *Repo) ListTeamWorkspaceGitSyncs(ctx context.Context, userID int64) ([]teammodel.TeamWorkspaceGitSync, error) {
	out := []teammodel.TeamWorkspaceGitSync{}
	teams := r.conn(ctx).Model(&teammodel.TeamMember{}).Select("team_id").Where("user_id = ?", userID)
	err := r.conn(ctx).Where("team_id IN (?)", teams).Order("id asc").Find(&out).Error
	return out, err
}

// ListTeamSharedWorkspaces are the workspaces shared with a team the
// account is in, whose syncs push its memory and the team's skills too.
func (r *Repo) ListTeamSharedWorkspaces(ctx context.Context, userID int64) ([]int64, error) {
	ids := []int64{}
	err := r.conn(ctx).Table("addon_teams_workspace_shares").
		Joins("JOIN addon_teams_members ON addon_teams_members.team_id = addon_teams_workspace_shares.team_id").
		Where("addon_teams_members.user_id = ?", userID).Distinct().Order("addon_teams_workspace_shares.workspace_id").
		Pluck("addon_teams_workspace_shares.workspace_id", &ids).Error
	return ids, err
}

// ListFailedTeamGitSyncAccounts is the members a team workspace sync whose
// last push failed, or was held back, pushes as.
func (r *Repo) ListFailedTeamGitSyncAccounts(ctx context.Context) ([]int64, error) {
	return failedGitSyncAccounts(r.conn(ctx), &teammodel.TeamWorkspaceGitSync{})
}

// HasFailedTeamGitSync reports whether a team workspace sync the account
// pushes as last failed, or was held back.
func (r *Repo) HasFailedTeamGitSync(ctx context.Context, userID int64) (bool, error) {
	return hasFailedGitSync(r.conn(ctx), &teammodel.TeamWorkspaceGitSync{}, userID)
}

// RecordTeamWorkspaceGitSync stores how a push of the sync went, as
// RecordWorkspaceGitSync does.
func (r *Repo) RecordTeamWorkspaceGitSync(ctx context.Context, row teammodel.TeamWorkspaceGitSync) error {
	return r.conn(ctx).Model(&teammodel.TeamWorkspaceGitSync{}).Where("id = ?", row.ID).Updates(map[string]any{
		"digest": row.Digest, "last_synced_at": row.LastSyncedAt, "last_commit": row.LastCommit,
		"last_url": row.LastURL, "last_error": row.LastError,
	}).Error
}
