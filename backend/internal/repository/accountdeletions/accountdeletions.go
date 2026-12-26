// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package accountdeletions reads the record of who was deleted, which stays
// whichever store keeps the accounts.
package accountdeletions

import (
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// Of reads the deletions of those of ids that are deleted accounts, on db.
func Of(db *gorm.DB, ids []int64) ([]model.AccountDeletion, error) {
	var ds []model.AccountDeletion
	err := db.Where("user_id IN ?", ids).Find(&ds).Error
	return ds, err
}
