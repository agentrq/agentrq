// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentlink

import "testing"

func TestAnErrorReadsAsItsText(t *testing.T) {
	if got := ErrQuestionCompleted.Error(); got != "the agent completed the question itself" {
		t.Fatalf("ErrQuestionCompleted.Error() = %q", got)
	}
}
