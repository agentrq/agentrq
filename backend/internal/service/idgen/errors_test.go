// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package idgen

import "testing"

func TestAnErrorReadsAsItsText(t *testing.T) {
	if got := ErrNoMAC.Error(); got != "idgen: no network interface with a MAC address" {
		t.Fatalf("ErrNoMAC.Error() = %q", got)
	}
}
