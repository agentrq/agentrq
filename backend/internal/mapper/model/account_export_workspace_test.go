// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// Which tools an agent may use unasked stays on the server; that there are any
// does not.
func TestFromWorkspaceEntityToAccountExport_SaysOnlyThatThereAreAllowedTools(t *testing.T) {
	out := FromWorkspaceEntityToAccountExport(entity.Workspace{AllowAllCommands: true, AutoAllowedTools: []string{"Bash"}})
	if !out.AllowAllCommands || !out.AllowedTools {
		t.Errorf("exported %+v", out)
	}
	if out := FromWorkspaceEntityToAccountExport(entity.Workspace{AutoAllowedTools: []string{}}); out.AllowAllCommands || out.AllowedTools {
		t.Errorf("one with neither is exported as %+v", out)
	}
}
