// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import "testing"

func TestHost(t *testing.T) {
	for domain, want := range map[string]string{"agentrq.com": "mcp.agentrq.com", "localhost": "", "127.0.0.1": "", "": ""} {
		if got := Host(domain); got != want {
			t.Errorf("Host(%q) = %q, want %q", domain, got, want)
		}
	}
}
