// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package postgres

import (
	"testing"
	"time"
)

func TestUserTimeout(t *testing.T) {
	for setting, want := range map[string]time.Duration{
		"":      deadPeerTimeout,
		"0":     0,
		"5000":  5 * time.Second,
		"45s":   45 * time.Second,
		"-1":    deadPeerTimeout,
		"-1s":   deadPeerTimeout,
		"later": deadPeerTimeout,
	} {
		if got := userTimeout(setting); got != want {
			t.Errorf("%q: %s, want %s", setting, got, want)
		}
	}
}
