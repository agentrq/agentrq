// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import "testing"

func TestAnErrorReadsAsItsText(t *testing.T) {
	if got := errCustomAgentsReply.Error(); got != "machine: unreadable custom agents reply" {
		t.Fatalf("errCustomAgentsReply.Error() = %q", got)
	}
}
