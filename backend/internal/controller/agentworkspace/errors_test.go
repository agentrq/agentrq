// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentworkspace

import "testing"

func TestAnErrorReadsAsItsText(t *testing.T) {
	if got := errTeammateMemoryReadOnly.Error(); got != "a teammate's memory is read-only: save to your own memory instead" {
		t.Fatalf("errTeammateMemoryReadOnly.Error() = %q", got)
	}
}
