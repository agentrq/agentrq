// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"strings"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	modelMapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
)

// The page is told which messages wait for the agent, from the row to its JSON.
func TestAWaitingMessageReachesThePage(t *testing.T) {
	for _, waits := range []bool{true, false} {
		m := modelMapper.FromMessageModelToMessageEntity(model.Message{ID: 1, WaitsForAgent: waits})
		b, err := json.Marshal(fromEntityMessagesToView([]entity.Message{m}))
		if err != nil || strings.Contains(string(b), `"waitsForAgent":true`) != waits {
			t.Errorf("waits %v: %s, %v", waits, b, err)
		}
	}
}
