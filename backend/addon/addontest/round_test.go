// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addontest

import (
	"context"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
)

func TestRounds(t *testing.T) {
	if _, ok := addon.Round(Stopping(t.Context())); ok {
		t.Error("a round began as the server stops")
	}
	soon, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	paused, over := Maintenance(soon)
	if _, ok := addon.Round(paused); ok {
		t.Error("a round began in maintenance")
	}
	over()
	paused, over = Maintenance(t.Context())
	over()
	end, ok := addon.Round(paused)
	if !ok {
		t.Fatal("no round began after it")
	}
	end()
}
