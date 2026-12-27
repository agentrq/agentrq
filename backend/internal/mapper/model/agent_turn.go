// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func FromSessionModelsToAgentTurnEntities(ms []model.Session) []entity.AgentTurn {
	out := make([]entity.AgentTurn, len(ms))
	for i, m := range ms {
		out[i] = entity.AgentTurn{
			SessionID:    m.ID,
			UserID:       m.UserID,
			WorkspaceID:  m.WorkspaceID,
			Kind:         m.Kind,
			Agent:        entity.SessionAgent(m.Kind, m.Agent),
			Asking:       m.Asking,
			UsageLimited: m.UsageLimited,
			QuietSince:   m.QuietSince,
			HeardAt:      m.HeardAt,
		}
	}
	return out
}
