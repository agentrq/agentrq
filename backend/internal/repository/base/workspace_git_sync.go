// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"slices"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"gorm.io/gorm/clause"
)

// GetWorkspaceGitSync returns a workspace's git sync, or ErrNotFound when it
// has none.
func (r *repository) GetWorkspaceGitSync(ctx context.Context, userID, workspaceID int64) (model.WorkspaceGitSync, error) {
	var out model.WorkspaceGitSync
	res := r.conn(ctx).Where("user_id = ? AND workspace_id = ?", userID, workspaceID).Limit(1).Find(&out)
	if res.Error != nil {
		return out, res.Error
	}
	if res.RowsAffected == 0 {
		return out, ErrNotFound
	}
	return out, nil
}

// SaveWorkspaceGitSync makes row the workspace's git sync, in place of any it
// had, and forgets the last push: a new target is pushed whole.
func (r *repository) SaveWorkspaceGitSync(ctx context.Context, row model.WorkspaceGitSync) error {
	return r.conn(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "workspace_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"updated_at", "user_id", "provider", "repo", "branch", "digest", "last_synced_at", "last_commit", "last_url", "last_error"}),
	}).Create(&row).Error
}

// ListWorkspaceGitSyncs returns the git syncs a change of the account's can
// reach: its own, and those of the workspaces shared with a team it is in,
// which push its memory and the team's skills too.
func (r *repository) ListWorkspaceGitSyncs(ctx context.Context, userID int64) ([]model.WorkspaceGitSync, error) {
	out := []model.WorkspaceGitSync{}
	shared := r.conn(ctx).Table("workspace_shares").Select("workspace_shares.workspace_id").
		Joins("JOIN team_members ON team_members.team_id = workspace_shares.team_id").
		Where("team_members.user_id = ?", userID)
	err := r.conn(ctx).Where("user_id = ?", userID).Or("workspace_id IN (?)", shared).Order("id asc").Find(&out).Error
	return out, err
}

// ListFailedGitSyncAccounts is the accounts with a sync whose last push
// failed, or was held back, so that a restart tries them again: a team
// workspace's by the member it pushes as.
func (r *repository) ListFailedGitSyncAccounts(ctx context.Context) ([]int64, error) {
	ids := []int64{}
	if err := r.conn(ctx).Model(&model.WorkspaceGitSync{}).Where("last_error <> ?", "").Distinct().Order("user_id").Pluck("user_id", &ids).Error; err != nil {
		return nil, err
	}
	team := []int64{}
	if err := r.conn(ctx).Model(&model.TeamWorkspaceGitSync{}).Where("last_error <> ?", "").Distinct().Order("user_id").Pluck("user_id", &team).Error; err != nil {
		return nil, err
	}
	for _, id := range team {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids, nil
}

// HasFailedGitSync reports whether the account has a sync whose last push
// failed, or was held back, as ListFailedGitSyncAccounts counts them: what a
// cluster instance asks when the account is routed to it.
func (r *repository) HasFailedGitSync(ctx context.Context, userID int64) (bool, error) {
	for _, m := range []any{&model.WorkspaceGitSync{}, &model.TeamWorkspaceGitSync{}} {
		var ids []int64
		if err := r.conn(ctx).Model(m).Where("user_id = ? AND last_error <> ?", userID, "").Limit(1).Pluck("id", &ids).Error; err != nil {
			return false, err
		}
		if len(ids) > 0 {
			return true, nil
		}
	}
	return false, nil
}

// RecordWorkspaceGitSync stores how a push of the sync went: its digest,
// time, commit, link and error. A sync deleted or replaced meanwhile, which
// a new ID shows, is left alone.
func (r *repository) RecordWorkspaceGitSync(ctx context.Context, row model.WorkspaceGitSync) error {
	return r.conn(ctx).Model(&model.WorkspaceGitSync{}).Where("id = ?", row.ID).Updates(map[string]any{
		"digest": row.Digest, "last_synced_at": row.LastSyncedAt, "last_commit": row.LastCommit,
		"last_url": row.LastURL, "last_error": row.LastError,
	}).Error
}

// DeleteWorkspaceGitSync stops a workspace's git sync, or returns
// ErrNotFound when it has none.
func (r *repository) DeleteWorkspaceGitSync(ctx context.Context, userID, workspaceID int64) error {
	res := r.conn(ctx).Where("user_id = ? AND workspace_id = ?", userID, workspaceID).Delete(&model.WorkspaceGitSync{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}
