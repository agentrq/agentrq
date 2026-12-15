// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package gitsync

import "testing"

func TestAnErrorReadsAsItsText(t *testing.T) {
	if got := ErrDenied.Error(); got != "the connection cannot write to this repository" {
		t.Fatalf("ErrDenied.Error() = %q", got)
	}
}
