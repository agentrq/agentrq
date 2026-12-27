// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

func TestAWorkspacesStateCarriesItsTerminalText(t *testing.T) {
	v := fromEntityAgentStateToView(&entity.AgentState{Terminal: &entity.AgentTerminal{Note: "n", Question: "q", LastScreen: "s"}})
	if got := v.Terminal; got == nil || got.Note != "n" || got.Question != "q" || got.LastScreen != "s" {
		t.Errorf("terminal = %+v", got)
	}
}
