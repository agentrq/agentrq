// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// ErrSiteShareEnded is an announce of a share that was ended or moved in
// another browser, by one that has not been told.
const ErrSiteShareEnded err = "the site's share has ended"

// ErrSiteConnectionOld is a write by a connection that is not its browser's
// latest: nothing is stored.
const ErrSiteConnectionOld err = "the browser has connected again since"

// maxSiteConnectDelay is more than a connect can be stored late by: a stored
// id further ahead than this is from a clock that ran ahead, and is replaced.
const maxSiteConnectDelay = time.Minute

// ConnectSiteBrowser makes a connection its browser's latest. It is
// ErrSiteConnectionOld when a later one is, ids being in the order of time:
// they hold their milliseconds from bit 23 up.
func (r *repository) ConnectSiteBrowser(ctx context.Context, by model.SiteBrowser) error {
	res := r.conn(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "user_id"}, {Name: "browser_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"connection_id", "updated_at"}),
		Where: clause.Where{Exprs: []clause.Expression{gorm.Expr(
			"site_browsers.connection_id < excluded.connection_id OR site_browsers.connection_id > excluded.connection_id + ?",
			maxSiteConnectDelay.Milliseconds()<<23)}},
	}).Create(&by)
	if res.Error == nil && res.RowsAffected == 0 {
		return ErrSiteConnectionOld
	}
	return res.Error
}

// asLatest runs fn while by is its browser's latest connection, and keeps it
// so: a later one waits for fn.
func (r *repository) asLatest(ctx context.Context, by model.SiteBrowser, fn func(tx *gorm.DB) error) error {
	return r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		var now []model.SiteBrowser
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("user_id = ? AND browser_id = ?", by.UserID, by.BrowserID).Find(&now).Error
		if err != nil {
			return err
		}
		if len(now) == 0 || now[0].ConnectionID != by.ConnectionID {
			return ErrSiteConnectionOld
		}
		return fn(tx)
	})
}

// UpsertSiteShare stores the share of s.Origin for s.UserID, replacing any
// earlier one. The always-allowed tools survive only while the workspace stays
// the same: approvals given for one workspace do not carry to another. The
// browser is added to the holders in the same statement, so that two
// announcing at once are both kept, after the browser of a row older than the
// holders.
//
// It is ErrSiteShareEnded, and nothing is stored, when the browser names a
// share that ended or moved without its knowing. So it is with made, for a
// site shared there already, when it no longer is and the browser has not had
// the share it is now.
func (r *repository) UpsertSiteShare(ctx context.Context, s model.SiteShare, connectionID int64, made bool) (model.SiteShare, error) {
	s.Holders = "," + s.BrowserID + ","
	var got model.SiteShare
	err := r.asLatest(ctx, model.SiteBrowser{UserID: s.UserID, BrowserID: s.BrowserID, ConnectionID: connectionID}, func(tx *gorm.DB) error {
		// Locked first: what another browser is ending now is then read below.
		var prev []model.SiteShare
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("user_id = ? AND origin = ?", s.UserID, s.Origin).Find(&prev).Error
		if err != nil {
			return err
		}
		moved := len(prev) > 0 && sharedInto(prev[0]) != sharedInto(s)
		if made && (len(prev) == 0 || prev[0].WorkspaceID != s.WorkspaceID && !slices.Contains(holders(prev[0]), s.BrowserID)) {
			return ErrSiteShareEnded
		}
		var untold []model.SiteShareEnd
		if err := tx.Where("user_id = ? AND origin = ? AND browser_id = ?", s.UserID, s.Origin, s.BrowserID).Find(&untold).Error; err != nil {
			return err
		}
		if len(untold) > 0 {
			if (moved || len(prev) == 0) && slices.ContainsFunc(untold, func(e model.SiteShareEnd) bool { return e.WorkspaceID == sharedInto(s) }) {
				return ErrSiteShareEnded
			}
			if err := tx.Delete(&untold).Error; err != nil {
				return err
			}
		}
		if moved {
			if err := endForOthers(tx, prev[0], s.BrowserID); err != nil {
				return err
			}
		}
		err = tx.Clauses(clause.OnConflict{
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
			return err
		}
		return tx.Where("user_id = ? AND origin = ?", s.UserID, s.Origin).First(&got).Error
	})
	return got, err
}

// sharedInto is the workspace the browsers that have s announce.
func sharedInto(s model.SiteShare) int64 { return cmp.Or(s.ForkWorkspaceID, s.WorkspaceID) }

// holders are the browsers that have s.
func holders(s model.SiteShare) []string {
	return append(strings.FieldsFunc(s.Holders, func(r rune) bool { return r == ',' }), s.BrowserID)
}

// endForOthers notes for each browser that has s, but browserID, that it is
// over, beside what else it has not been told.
func endForOthers(tx *gorm.DB, s model.SiteShare, browserID string) error {
	var ends []model.SiteShareEnd
	for _, holder := range holders(s) {
		if holder != browserID {
			ends = append(ends, model.SiteShareEnd{UserID: s.UserID, Origin: s.Origin, BrowserID: holder, WorkspaceID: sharedInto(s)})
		}
	}
	if len(ends) == 0 {
		return nil
	}
	return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&ends).Error
}

// DeleteSiteShare removes the user's share of origin for a browser that
// holds it, and reports whether it did. The others that hold it are to be
// told, and this one knows. A browser id has no LIKE wildcard.
func (r *repository) DeleteSiteShare(ctx context.Context, by model.SiteBrowser, origin string) (bool, error) {
	var ended []model.SiteShare
	err := r.asLatest(ctx, by, func(tx *gorm.DB) error {
		err := tx.Clauses(returning(tx, &model.SiteShare{})).Where("user_id = ? AND origin = ? AND (browser_id = ? OR holders LIKE ?)",
			by.UserID, origin, by.BrowserID, "%,"+by.BrowserID+",%").Delete(&ended).Error
		if err != nil {
			return err
		}
		if len(ended) > 0 {
			if err := endForOthers(tx, ended[0], by.BrowserID); err != nil {
				return err
			}
		}
		return tx.Where("user_id = ? AND origin = ? AND browser_id = ?", by.UserID, origin, by.BrowserID).Delete(&model.SiteShareEnd{}).Error
	})
	return err == nil && len(ended) > 0, err
}

// ForgetSiteShare is for a browser about to be told that its share of origin
// ended or moved: the one another browser has now is not its own. What it had
// stays out of date until it withdraws it, as it may never hear.
func (r *repository) ForgetSiteShare(ctx context.Context, by model.SiteBrowser, origin string) error {
	holder := "," + by.BrowserID + ","
	return r.asLatest(ctx, by, func(tx *gorm.DB) error {
		return tx.Model(&model.SiteShare{}).
			Where("user_id = ? AND origin = ? AND browser_id <> ? AND holders LIKE ?", by.UserID, origin, by.BrowserID, "%"+holder+"%").
			UpdateColumn("holders", gorm.Expr("REPLACE(holders, ?, '')", holder)).Error
	})
}

// DeleteSiteShareAsFiled removes the user's share of origin only while it is
// still by's and in workspaceID, and reports whether it did.
func (r *repository) DeleteSiteShareAsFiled(ctx context.Context, by model.SiteBrowser, origin string, workspaceID int64) (bool, error) {
	var deleted int64
	err := r.asLatest(ctx, by, func(tx *gorm.DB) error {
		res := tx.Where("user_id = ? AND origin = ? AND browser_id = ? AND workspace_id = ?",
			by.UserID, origin, by.BrowserID, workspaceID).Delete(&model.SiteShare{})
		deleted = res.RowsAffected
		return res.Error
	})
	return err == nil && deleted > 0, err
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

// AllowSiteTool lets a workspace call a tool of the site it is shared without
// asking, and reports whether it had to ask until now; gorm.ErrRecordNotFound
// when the site is not shared there. It adds to the list as stored, held
// meanwhile: a share moved to another workspace since takes no approval along.
func (r *repository) AllowSiteTool(ctx context.Context, workspaceID, userID int64, origin, tool string) (bool, error) {
	added := false
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		var s model.SiteShare
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("workspace_id = ? AND user_id = ? AND origin = ?", workspaceID, userID, origin).Take(&s).Error
		if err != nil {
			return err
		}
		var list string
		if list, added = withName(s.AlwaysAllow, tool); !added {
			return nil
		}
		return tx.Model(&model.SiteShare{}).Where("id = ?", s.ID).Update("always_allow", list).Error
	})
	return added && err == nil, err
}
