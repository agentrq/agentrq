// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamrepo

import (
	"context"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
)

// LastStart is when the add-on's last start began, and false when it never
// started.
func (r *Repo) LastStart(ctx context.Context) (time.Time, bool, error) {
	var rows []teammodel.Start
	if err := r.conn(ctx).Where("id = ?", teammodel.StartID).Limit(1).Find(&rows).Error; err != nil {
		return time.Time{}, false, err
	}
	if len(rows) == 0 {
		return time.Time{}, false, nil
	}
	return rows[0].CaughtUpAt, true, nil
}

// MarkStart records a start that began at at, which the next start catches
// up from. One that began before the start recorded, as when two instances
// start together, leaves it.
func (r *Repo) MarkStart(ctx context.Context, at time.Time) error {
	err := r.conn(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&teammodel.Start{ID: teammodel.StartID, CaughtUpAt: at}).Error
	if err != nil {
		return err
	}
	return r.conn(ctx).Model(&teammodel.Start{}).Where("id = ? AND caught_up_at < ?", teammodel.StartID, at).
		UpdateColumn("caught_up_at", at).Error
}

// MoveWorkspaceIDs moves the team rows by each reset, in the order given,
// in one transaction. A reset whose rows moved already moves nothing.
func (r *Repo) MoveWorkspaceIDs(ctx context.Context, resets []addon.WorkspaceIDReset) error {
	if len(resets) == 0 {
		return nil
	}
	return r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		for _, x := range resets {
			if err := MoveWorkspaceID(tx, x.OldID, x.NewID); err != nil {
				return err
			}
		}
		return nil
	})
}

// SharedWorkspaceOwners are the accounts with a workspace shared with a
// team, each once.
func (r *Repo) SharedWorkspaceOwners(ctx context.Context) ([]int64, error) {
	ids := []int64{}
	err := r.conn(ctx).Model(&teammodel.WorkspaceShare{}).Distinct().Order("user_id").Pluck("user_id", &ids).Error
	return ids, err
}
