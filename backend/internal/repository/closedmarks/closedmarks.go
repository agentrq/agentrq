// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package closedmarks keeps the one mark in closed_accounts_marks, on every
// database the server runs on.
package closedmarks

import (
	"context"

	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
)

// Repository reads and changes the mark.
type Repository interface {
	// Read answers the mark, 0 when it was never set.
	Read(ctx context.Context) (int64, error)
	// Set replaces it.
	Set(ctx context.Context, mark int64) error
}

// _id is the one row's.
const _id = 1

type repository struct {
	db dbconn.DBConn
}

// New returns the repository on db.
func New(db dbconn.DBConn) Repository {
	return &repository{db: db}
}

func (r *repository) Read(ctx context.Context) (int64, error) {
	var rows []model.ClosedAccountsMark
	err := r.db.Conn(ctx).WithContext(ctx).Where("id = ?", _id).Limit(1).Find(&rows).Error
	if err != nil || len(rows) == 0 {
		return 0, err
	}
	return rows[0].Mark, nil
}

func (r *repository) Set(ctx context.Context, mark int64) error {
	return r.db.Conn(ctx).WithContext(ctx).
		Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "id"}}, DoUpdates: clause.AssignmentColumns([]string{"mark"})}).
		Create(&model.ClosedAccountsMark{ID: _id, Mark: mark}).Error
}
