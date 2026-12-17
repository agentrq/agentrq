// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"gorm.io/gorm/clause"
)

// RedeemOAuthCode writes redemption unless its code was redeemed already, and
// reports whether it did. It first deletes the redemptions made before expired.
func (r *repository) RedeemOAuthCode(ctx context.Context, redemption model.OAuthCodeRedemption, expired time.Time) (bool, error) {
	if err := r.conn(ctx).Where("redeemed_at < ?", expired).Delete(&model.OAuthCodeRedemption{}).Error; err != nil {
		return false, err
	}
	res := r.conn(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&redemption)
	return res.RowsAffected == 1, res.Error
}
