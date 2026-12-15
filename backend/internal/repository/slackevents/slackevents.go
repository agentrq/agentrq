// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package slackevents keeps the claims on Slack events, in
// slack_event_claims, on every database the server runs on: an event's
// first claim wins, however many instances race on it.
package slackevents

import (
	"context"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
	"gorm.io/gorm/clause"
)

// Repository writes and sweeps the claims.
type Repository interface {
	// Claim writes claim unless its event is claimed already, and reports
	// whether it did.
	Claim(ctx context.Context, claim model.SlackEventClaim) (bool, error)
	// Sweep deletes the claims made before before, and returns how many.
	Sweep(ctx context.Context, before time.Time) (int64, error)
}

type repository struct {
	db dbconn.DBConn
}

// New returns the repository on db.
func New(db dbconn.DBConn) Repository {
	return &repository{db: db}
}

func (r *repository) Claim(ctx context.Context, claim model.SlackEventClaim) (bool, error) {
	res := r.db.Conn(ctx).WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&claim)
	return res.RowsAffected == 1, res.Error
}

func (r *repository) Sweep(ctx context.Context, before time.Time) (int64, error) {
	res := r.db.Conn(ctx).WithContext(ctx).Where("claimed_at < ?", before).Delete(&model.SlackEventClaim{})
	return res.RowsAffected, res.Error
}
