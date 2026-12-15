// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentlaunch

import "testing"

func TestAnErrorReadsAsItsText(t *testing.T) {
	if got := ErrNoClaudeTerminal.Error(); got != "no Claude Code is running in a terminal for this workspace" {
		t.Fatalf("ErrNoClaudeTerminal.Error() = %q", got)
	}
}
