// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"gorm.io/gorm"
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
	return r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		if err := ownedStill(tx, row.UserID, row.WorkspaceID); err != nil {
			return err
		}
		return tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "workspace_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"updated_at", "user_id", "provider", "repo", "branch", "digest", "last_synced_at", "last_commit", "last_url", "last_error"}),
		}).Create(&row).Error
	})
}

// ListWorkspaceGitSyncs returns the git syncs a change of the account's can
// reach: its own, and those of the workspaces also lists, which an add-on
// says the change reaches too.
func (r *repository) ListWorkspaceGitSyncs(ctx context.Context, userID int64, also []int64) ([]model.WorkspaceGitSync, error) {
	out := []model.WorkspaceGitSync{}
	query := r.conn(ctx).Where("user_id = ?", userID)
	if len(also) > 0 {
		query = query.Or("workspace_id IN ?", also)
	}
	err := query.Order("id asc").Find(&out).Error
	return out, err
}

// ListFailedGitSyncAccounts is the accounts with a workspace sync whose last
// push failed, or was held back, so that a restart tries them again.
func (r *repository) ListFailedGitSyncAccounts(ctx context.Context) ([]int64, error) {
	return failedGitSyncAccounts(r.conn(ctx), &model.WorkspaceGitSync{})
}

// HasFailedGitSync reports whether the account has a workspace sync whose
// last push failed, or was held back, as ListFailedGitSyncAccounts counts
// them: what a cluster instance asks when the account is routed to it.
func (r *repository) HasFailedGitSync(ctx context.Context, userID int64) (bool, error) {
	return hasFailedGitSync(r.conn(ctx), &model.WorkspaceGitSync{}, userID)
}

// failedGitSyncAccounts are the accounts of the syncs in m's table whose
// last push failed, sorted.
func failedGitSyncAccounts(db *gorm.DB, m any) ([]int64, error) {
	ids := []int64{}
	err := db.Model(m).Where("last_error <> ?", "").Distinct().Order("user_id").Pluck("user_id", &ids).Error
	return ids, err
}

func hasFailedGitSync(db *gorm.DB, m any, userID int64) (bool, error) {
	var ids []int64
	if err := db.Model(m).Where("user_id = ? AND last_error <> ?", userID, "").Limit(1).Pluck("id", &ids).Error; err != nil {
		return false, err
	}
	return len(ids) > 0, nil
}

// RecordWorkspaceGitSync stores how a push of the sync went: its digest,
// time, commit, link and error. A sync deleted or replaced meanwhile, which
// a new ID shows, is left alone. One that went well has removed what a former
// account's pushes wrote, unless the sync moved to another meanwhile.
func (r *repository) RecordWorkspaceGitSync(ctx context.Context, row model.WorkspaceGitSync) error {
	set := map[string]any{
		"digest": row.Digest, "last_synced_at": row.LastSyncedAt, "last_commit": row.LastCommit,
		"last_url": row.LastURL, "last_error": row.LastError,
	}
	if row.LastError == "" {
		set["former_user_id"] = gorm.Expr("CASE WHEN user_id = ? THEN 0 ELSE former_user_id END", row.UserID)
	}
	return r.conn(ctx).Model(&model.WorkspaceGitSync{}).Where("id = ?", row.ID).Updates(set).Error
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
