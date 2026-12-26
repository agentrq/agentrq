// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package telemetry writes what the server counts: the records, the MCP
// clients they name and the ids of the add-ons' actions.
package telemetry

import (
	"context"

	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
)

// Repository writes the telemetry rows.
type Repository interface {
	// AddRecords writes a batch of records.
	AddRecords(ctx context.Context, records []model.Telemetry) error
	// AddMCPClient writes client unless its id is there already.
	AddMCPClient(ctx context.Context, client model.MCPClient) error
	// AddOnActions reads the ids given to add-ons' actions, lowest first.
	AddOnActions(ctx context.Context) ([]model.TelemetryAddOnAction, error)
	// AddAddOnActions writes those of actions whose id and name are free.
	AddAddOnActions(ctx context.Context, actions []model.TelemetryAddOnAction) error
}

type repository struct {
	db dbconn.DBConn
}

// New returns the repository on db.
func New(db dbconn.DBConn) Repository {
	return &repository{db: db}
}

func (r *repository) AddRecords(ctx context.Context, records []model.Telemetry) error {
	return r.db.Conn(ctx).Create(&records).Error
}

func (r *repository) AddMCPClient(ctx context.Context, client model.MCPClient) error {
	return r.db.Conn(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&client).Error
}

func (r *repository) AddOnActions(ctx context.Context) ([]model.TelemetryAddOnAction, error) {
	var rows []model.TelemetryAddOnAction
	err := r.db.Conn(ctx).Order("id").Find(&rows).Error
	return rows, err
}

func (r *repository) AddAddOnActions(ctx context.Context, actions []model.TelemetryAddOnAction) error {
	return r.db.Conn(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&actions).Error
}
