// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentworkspace

import "testing"

func TestAnErrorReadsAsItsText(t *testing.T) {
	if got := errOtherMemoryReadOnly.Error(); got != "only this workspace's own memory can be changed here" {
		t.Fatalf("errOtherMemoryReadOnly.Error() = %q", got)
	}
}
