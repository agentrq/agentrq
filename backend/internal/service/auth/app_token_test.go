// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import (
	"testing"

	"github.com/agentrq/agentrq/backend/addon"
)

func TestAppToken(t *testing.T) {
	token := addon.NewAppToken(5, "secret")
	for header, want := range map[string]string{
		"Bearer " + token: token, "bearer " + token: token,
		"": "", token: "", "Basic " + token: "", "Bearer another": "", "Bearer " + addon.AppTokenPrefix + "5": "",
	} {
		if got := AppToken(header); got != want {
			t.Errorf("AppToken(%q) = %q, want %q", header, got, want)
		}
	}
}
