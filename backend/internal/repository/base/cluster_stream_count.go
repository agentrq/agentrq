// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"gorm.io/gorm/clause"
)

// SaveClusterStreamCount makes row its instance's count, in place of the
// one it had.
func (r *repository) SaveClusterStreamCount(ctx context.Context, row model.ClusterStreamCount) error {
	return r.conn(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "instance_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"by_account", "updated_at"}),
	}).Create(&row).Error
}

// DeleteClusterStreamCount removes an instance's count; none is no error.
func (r *repository) DeleteClusterStreamCount(ctx context.Context, instanceID string) error {
	return r.conn(ctx).Where("instance_id = ?", instanceID).Delete(&model.ClusterStreamCount{}).Error
}

// ListClusterStreamCounts is every instance's count, by instance id.
func (r *repository) ListClusterStreamCounts(ctx context.Context) ([]model.ClusterStreamCount, error) {
	var rows []model.ClusterStreamCount
	err := r.conn(ctx).Order("instance_id").Find(&rows).Error
	return rows, err
}
