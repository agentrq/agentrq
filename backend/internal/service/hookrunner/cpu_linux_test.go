// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package hookrunner

import "testing"

func TestAClockThatIsNotThere(t *testing.T) {
	// No thread has this id.
	tid := int32(1 << 28)
	if d, ok := clockTime(^tid<<3 | 6); ok || d != 0 {
		t.Errorf("read %s, %v", d, ok)
	}
}
