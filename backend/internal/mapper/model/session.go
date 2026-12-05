// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func FromSessionActivityEntitiesToSessionActivityModels(es []entity.SessionActivity) []model.SessionActivity {
	out := make([]model.SessionActivity, len(es))
	for i, e := range es {
		out[i] = model.SessionActivity(e)
	}
	return out
}
