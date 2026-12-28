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

// RaiseAgentTokenNumber adds one to an account's number and answers it, in one
// statement: two servers raising it at once raise it twice.
func (r *repository) RaiseAgentTokenNumber(ctx context.Context, userID int64) (int64, error) {
	row := model.AgentTokenNumber{UserID: userID, Number: 1, UpdatedAt: time.Now().UTC()}
	err := r.conn(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "user_id"}},
		DoUpdates: clause.Assignments(map[string]any{"number": gorm.Expr("agent_token_numbers.number + 1"), "updated_at": row.UpdatedAt}),
	}, clause.Returning{Columns: []clause.Column{{Name: "number"}}}).Create(&row).Error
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
