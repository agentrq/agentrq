// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clustermembers

import "testing"

func TestAnErrorReadsAsItsText(t *testing.T) {
	if got := ErrList.Error(); got != "list" {
		t.Fatalf("ErrList.Error() = %q", got)
	}
}
