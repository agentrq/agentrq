// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import "testing"

func TestAnAppAdminErrorReadsAsItsMessage(t *testing.T) {
	if got := (&AppAdminError{Message: "taken", Conflict: true}).Error(); got != "taken" {
		t.Errorf("got %q", got)
	}
}
