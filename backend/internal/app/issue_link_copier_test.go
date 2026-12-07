// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import "testing"

// Projects off copy no links; on, a copier is made.
func TestIssueLinkCopierFollowsProjects(t *testing.T) {
	if c := issueLinkCopier(false, 10, "https://x.io", nil, nil, nil); c != nil {
		t.Error("a copier with projects off")
	}
	if c := issueLinkCopier(true, 10, "https://x.io", nil, nil, nil); c == nil {
		t.Error("no copier with projects on")
	}
}
