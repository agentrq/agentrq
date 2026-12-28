// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// RaiseAgentTokenNumber adds one to an account's number and answers it, and lets
// the machines connected now renew their tokens for it: those heard from since
// heardSince, let in until now, and no second socket since calmSince. In one
// transaction, so no server sees the number without them.
func (r *repository) RaiseAgentTokenNumber(ctx context.Context, userID int64, heardSince, calmSince time.Time, ask []int64) (int64, error) {
	var number int64
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) (err error) {
		number, err = RaiseAgentTokenNumberIn(tx, userID, heardSince, calmSince, ask)
		return err
	})
	return number, err
}

// RaiseAgentTokenNumberIn is RaiseAgentTokenNumber as part of tx, a write of
// the caller's: it holds when that is committed, and takes no other connection.
func RaiseAgentTokenNumberIn(tx *gorm.DB, userID int64, heardSince, calmSince time.Time, ask []int64) (int64, error) {
	// Whatever tx was last asked, none of it applies here.
	tx = tx.Session(&gorm.Session{NewDB: true})
	row := model.AgentTokenNumber{UserID: userID, Number: 1, UpdatedAt: time.Now().UTC()}
	// One statement adds it: two servers raising at once raise it twice.
	err := tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "user_id"}},
		DoUpdates: clause.Assignments(map[string]any{"number": gorm.Expr("agent_token_numbers.number + 1"), "updated_at": row.UpdatedAt}),
	}, clause.Returning{Columns: []clause.Column{{Name: "number"}}}).Create(&row).Error
	if err != nil {
		return 0, err
	}
	// A code made before would add a machine taken to be made since.
	if err := tx.Where("user_id = ? AND used_at IS NULL", userID).Delete(&model.EnrolmentCode{}).Error; err != nil {
		return 0, err
	}
	renewed := tx.Model(&model.Machine{})
	if len(ask) > 0 {
		renewed = renewed.Where("id NOT IN ?", ask)
	}
	err = renewed.
		Where("user_id = ? AND instance_id <> '' AND last_seen_at >= ?", userID, heardSince).
		Where("contested_at IS NULL OR contested_at < ?", calmSince).
		Where("token_number >= ? OR (renew_number >= ? AND renew_from = connected_from)", row.Number-1, row.Number-1).
		UpdateColumns(map[string]any{"renew_number": row.Number, "renew_from": gorm.Expr("connected_from"), "confirmed_at": nil}).Error
	return row.Number, err
}

// AgentTokenNumber is an account's number, 0 while nobody has left it.
func (r *repository) AgentTokenNumber(ctx context.Context, userID int64) (int64, error) {
	var row model.AgentTokenNumber
	err := r.conn(ctx).Where("user_id = ?", userID).Limit(1).Find(&row).Error
	return row.Number, err
}

// ListAgentTokenNumbers lists the accounts somebody has left, with their
// numbers.
func (r *repository) ListAgentTokenNumbers(ctx context.Context) (map[int64]int64, error) {
	var rows []model.AgentTokenNumber
	if err := r.conn(ctx).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[int64]int64, len(rows))
	for _, row := range rows {
		out[row.UserID] = row.Number
	}
	return out, nil
}
