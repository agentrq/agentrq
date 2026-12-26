// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package region keeps the region this server last ran as.
package region

import (
	"context"
	"fmt"

	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/accounts"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
)

const (
	// ErrRead is the recorded region failing to be read.
	ErrRead err = "regions: read this server's recorded region"
	// ErrRecord is the region failing to be written.
	ErrRecord err = "regions: record this server's region"
	// ErrAccounts is the accounts failing to be read.
	ErrAccounts err = "regions: look for accounts"
)

// rowID is the table's one row.
const rowID = 1

type (
	// Repository reads and writes the recorded region.
	Repository interface {
		// Recorded is the region's id, empty before the first one.
		Recorded(ctx context.Context) (string, error)
		Record(ctx context.Context, id string) error
		// HasAccounts is whether anyone has an account here.
		HasAccounts(ctx context.Context) (bool, error)
	}

	repository struct{ db dbconn.DBConn }
)

// New returns the repository on db.
func New(db dbconn.DBConn) Repository { return &repository{db: db} }

func (r *repository) Recorded(ctx context.Context) (string, error) {
	var rows []model.ServerRegion
	if err := r.db.Conn(ctx).Where("id = ?", rowID).Find(&rows).Error; err != nil {
		return "", fmt.Errorf("%w: %w", ErrRead, err)
	}
	if len(rows) == 0 {
		return "", nil
	}
	return rows[0].RegionID, nil
}

func (r *repository) Record(ctx context.Context, id string) error {
	row := model.ServerRegion{ID: rowID, RegionID: id}
	if err := r.db.Conn(ctx).Clauses(clause.OnConflict{UpdateAll: true}).Create(&row).Error; err != nil {
		return fmt.Errorf("%w: %w", ErrRecord, err)
	}
	return nil
}

func (r *repository) HasAccounts(ctx context.Context) (bool, error) {
	has, err := accounts.Any(r.db.Conn(ctx))
	if err != nil {
		return false, fmt.Errorf("%w: %w", ErrAccounts, err)
	}
	return has, nil
}
