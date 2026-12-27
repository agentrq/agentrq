// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package bootclock

import "testing"

func TestSinceNeverGoesBack(t *testing.T) {
	first := Since()
	if first < 0 || Since() < first {
		t.Fatalf("Since = %v, then less", first)
	}
}
