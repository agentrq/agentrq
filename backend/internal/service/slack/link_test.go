// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package slack

import "testing"

func TestLinkKeepsItsLabelAsText(t *testing.T) {
	want := "<https://x/t|«a &lt;!here&gt; &amp; b»>"
	if got := Link("https://x/t", "«a <!here> & b»"); got != want {
		t.Errorf("Link = %q, want %q", got, want)
	}
}
