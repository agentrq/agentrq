// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"fmt"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// SaveClusterStreamCount makes row its instance's count, in place of the
// one it had. updated_at is the database's clock, never row's: instances'
// clocks may disagree.
func (r *repository) SaveClusterStreamCount(ctx context.Context, row model.ClusterStreamCount) error {
	return r.conn(ctx).Model(&model.ClusterStreamCount{}).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "instance_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"by_account", "updated_at"}),
	}).Create(map[string]any{
		"instance_id": row.InstanceID,
		"by_account":  row.ByAccount,
		"updated_at":  gorm.Expr("CURRENT_TIMESTAMP"),
	}).Error
}

// DeleteClusterStreamCount removes an instance's count; none is no error.
func (r *repository) DeleteClusterStreamCount(ctx context.Context, instanceID string) error {
	return r.conn(ctx).Where("instance_id = ?", instanceID).Delete(&model.ClusterStreamCount{}).Error
}

// DeleteClusterStreamCountsOlderThan removes the counts not written for age,
// by the database's clock: those of instances gone without a clean shutdown.
func (r *repository) DeleteClusterStreamCountsOlderThan(ctx context.Context, age time.Duration) error {
	now, err := r.databaseNow(ctx)
	if err != nil {
		return err
	}
	return r.conn(ctx).Where("updated_at < ?", now.Add(-age)).Delete(&model.ClusterStreamCount{}).Error
}

// ListClusterStreamCounts is every instance's count, by instance id, and
// the database's clock to judge their age by.
func (r *repository) ListClusterStreamCounts(ctx context.Context) ([]model.ClusterStreamCount, time.Time, error) {
	now, err := r.databaseNow(ctx)
	if err != nil {
		return nil, time.Time{}, err
	}
	var rows []model.ClusterStreamCount
	err = r.conn(ctx).Order("instance_id").Find(&rows).Error
	return rows, now, err
}

// databaseNow is the database's CURRENT_TIMESTAMP.
func (r *repository) databaseNow(ctx context.Context) (time.Time, error) {
	var now databaseClock
	err := r.conn(ctx).Raw("SELECT CURRENT_TIMESTAMP").Row().Scan(&now)
	return now.Time, err
}

// databaseClock scans CURRENT_TIMESTAMP: a time on Postgres, UTC text on
// SQLite.
type databaseClock struct{ time.Time }

func (c *databaseClock) Scan(v any) error {
	switch v := v.(type) {
	case time.Time:
		c.Time = v
		return nil
	case string:
		t, err := time.ParseInLocation(time.DateTime, v, time.UTC)
		c.Time = t
		return err
	}
	return fmt.Errorf("database clock: unexpected %T", v)
}
