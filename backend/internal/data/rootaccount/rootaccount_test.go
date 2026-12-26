// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package rootaccount

import "testing"

func TestIsEmail(t *testing.T) {
	for email, want := range map[string]bool{Email: true, " Root@AgentRQ.local ": true, "": false, "groot@agentrq.local": false, "root@agentrq.local.example.com": false} {
		if IsEmail(email) != want {
			t.Errorf("IsEmail(%q) = %v", email, !want)
		}
	}
}
