// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package mailfailures keeps whether the server's emails go out, in
// _app_mail_failures, so that every instance's admin pages say the same.
package mailfailures

import (
	"context"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// _id is the one row.
const _id = 1

// Repository reads and writes the failure kept.
type Repository interface {
	// Get is the failure kept, the zero value when emails go out.
	Get(ctx context.Context) (model.MailFailure, error)
	// Record keeps a failure at at: Since stays that of the first one.
	Record(ctx context.Context, at time.Time, reason string) error
	// Clear drops the failure, as an email went out.
	Clear(ctx context.Context) error
}

type repository struct {
	db dbconn.DBConn
}

// New returns the repository on db.
func New(db dbconn.DBConn) Repository {
	return &repository{db: db}
}

func (r *repository) conn(ctx context.Context) *gorm.DB {
	return r.db.Conn(ctx).WithContext(ctx)
}

func (r *repository) Get(ctx context.Context) (model.MailFailure, error) {
	var rows []model.MailFailure
	if err := r.conn(ctx).Where("id = ?", _id).Find(&rows).Error; err != nil || len(rows) == 0 {
		return model.MailFailure{}, err
	}
	return rows[0], nil
}

func (r *repository) Record(ctx context.Context, at time.Time, reason string) error {
	return r.conn(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "id"}},
		DoUpdates: clause.AssignmentColumns([]string{"last_at", "reason"}),
	}).Create(&model.MailFailure{ID: _id, Since: at, LastAt: at, Reason: reason}).Error
}

func (r *repository) Clear(ctx context.Context) error {
	return r.conn(ctx).Where("id = ?", _id).Delete(&model.MailFailure{}).Error
}
