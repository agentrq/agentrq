// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"encoding/json"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// UpsertSiteShare stores the share of s.Origin for s.UserID, replacing any
// earlier one. The always-allowed tools survive only while the workspace stays
// the same: approvals given for one workspace do not carry to another. The
// browser is added to the holders in the same statement, so that two
// announcing at once are both kept, after the browser of a row older than the
// holders.
func (r *repository) UpsertSiteShare(ctx context.Context, s model.SiteShare) (model.SiteShare, error) {
	s.Holders = "," + s.BrowserID + ","
	err := r.conn(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "user_id"}, {Name: "origin"}},
		DoUpdates: append(clause.AssignmentColumns([]string{"workspace_id", "fork_workspace_id", "browser_id", "instance_id", "last_url", "tools", "updated_at"}),
			clause.Assignment{Column: clause.Column{Name: "always_allow"}, Value: gorm.Expr(
				"CASE WHEN site_shares.workspace_id = excluded.workspace_id THEN site_shares.always_allow ELSE '[]' END")},
			clause.Assignment{Column: clause.Column{Name: "holders"}, Value: gorm.Expr(
				"CASE WHEN site_shares.holders LIKE '%' || excluded.holders || '%' THEN site_shares.holders" +
					" WHEN site_shares.holders = '' AND site_shares.browser_id <> excluded.browser_id THEN ',' || site_shares.browser_id || ',' || excluded.holders" +
					" ELSE site_shares.holders || excluded.holders END")}),
	}).Create(&s).Error
	if err != nil {
		return model.SiteShare{}, err
	}
	var got model.SiteShare
	err = r.conn(ctx).Where("user_id = ? AND origin = ?", s.UserID, s.Origin).First(&got).Error
	return got, err
}

// UpdateSiteShare is UpsertSiteShare for a browser that had the share before:
// it makes none, and reports whether there was one to update. One that is in
// another workspace, and that the browser never had, was made after its own
// ended, and is left. One statement, so a share cannot end in between.
func (r *repository) UpdateSiteShare(ctx context.Context, s model.SiteShare) (bool, error) {
	holder := "," + s.BrowserID + ","
	res := r.conn(ctx).Model(&model.SiteShare{}).
		Where("user_id = ? AND origin = ?", s.UserID, s.Origin).
		Where("browser_id = ? OR holders LIKE ? OR (workspace_id = ? AND fork_workspace_id = ?)", s.BrowserID, "%"+holder+"%", s.WorkspaceID, s.ForkWorkspaceID).
		Updates(map[string]any{
			"workspace_id": s.WorkspaceID, "fork_workspace_id": s.ForkWorkspaceID, "browser_id": s.BrowserID,
			"instance_id": s.InstanceID, "last_url": s.LastURL, "tools": s.Tools,
			"always_allow": gorm.Expr("CASE WHEN workspace_id = ? THEN always_allow ELSE '[]' END", s.WorkspaceID),
			"holders": gorm.Expr("CASE WHEN holders LIKE ? THEN holders WHEN holders = '' AND browser_id <> ? THEN ',' || browser_id || ',' || ? ELSE holders || ? END",
				"%"+holder+"%", s.BrowserID, holder, holder),
		})
	return res.RowsAffected > 0, res.Error
}

// DeleteSiteShare removes the user's share of origin for a browser that
// holds it, and reports whether it did. A browser id has no LIKE wildcard.
func (r *repository) DeleteSiteShare(ctx context.Context, userID int64, origin, browserID string) (bool, error) {
	res := r.conn(ctx).Where("user_id = ? AND origin = ? AND (browser_id = ? OR holders LIKE ?)",
		userID, origin, browserID, "%,"+browserID+",%").Delete(&model.SiteShare{})
	return res.RowsAffected > 0, res.Error
}

// DeleteSiteShareAsFiled removes the user's share of origin only while it is
// still browserID's and in workspaceID, and reports whether it did.
func (r *repository) DeleteSiteShareAsFiled(ctx context.Context, userID int64, origin, browserID string, workspaceID int64) (bool, error) {
	res := r.conn(ctx).Where("user_id = ? AND origin = ? AND browser_id = ? AND workspace_id = ?",
		userID, origin, browserID, workspaceID).Delete(&model.SiteShare{})
	return res.RowsAffected > 0, res.Error
}

// ListSiteSharesForWorkspace returns the sites shared into a workspace, by origin.
func (r *repository) ListSiteSharesForWorkspace(ctx context.Context, workspaceID, userID int64) ([]model.SiteShare, error) {
	var shares []model.SiteShare
	err := r.conn(ctx).Where("workspace_id = ? AND user_id = ?", workspaceID, userID).
		Order("origin asc").Find(&shares).Error
	return shares, err
}

// ListSiteSharesForUser returns every site the user has shared, by origin.
func (r *repository) ListSiteSharesForUser(ctx context.Context, userID int64) ([]model.SiteShare, error) {
	var shares []model.SiteShare
	err := r.conn(ctx).Where("user_id = ?", userID).Order("origin asc").Find(&shares).Error
	return shares, err
}

// GetSiteShare returns the share of origin in a workspace, or
// gorm.ErrRecordNotFound.
func (r *repository) GetSiteShare(ctx context.Context, workspaceID, userID int64, origin string) (model.SiteShare, error) {
	var s model.SiteShare
	err := r.conn(ctx).Where("workspace_id = ? AND user_id = ? AND origin = ?", workspaceID, userID, origin).
		First(&s).Error
	return s, err
}

// SetSiteShareAlwaysAllow replaces the tools a share may call without asking.
func (r *repository) SetSiteShareAlwaysAllow(ctx context.Context, id int64, names []string) error {
	if names == nil {
		names = []string{}
	}
	b, _ := json.Marshal(names)
	return r.conn(ctx).Model(&model.SiteShare{}).Where("id = ?", id).Update("always_allow", string(b)).Error
}
