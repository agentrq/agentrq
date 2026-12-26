// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// FromAccountIDResetModelToFormerAccountEntity is the id an account had before
// a recorded reset, and the one it was given.
func FromAccountIDResetModelToFormerAccountEntity(r model.AccountIDReset) entity.FormerAccount {
	return entity.FormerAccount{Former: r.OldID, Account: r.NewID}
}
