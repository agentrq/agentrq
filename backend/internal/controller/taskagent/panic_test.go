// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package taskagent

import (
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/recovery/recoverytest"
)

// Each of these panics, having nothing to work with: without its recover the
// test binary ends.
func TestAPanicWritingNamesIsRecovered(t *testing.T) {
	c := &controller{pendingAgents: map[int64]string{1: "a"}}
	recoverytest.Want(t, "[taskagent] writing new agent names", c.writePending)
	// The lock is free again.
	recoverytest.Want(t, "[taskagent] writing new agent names", func() {
		c.pendingAgents[2] = "b"
		c.writePending()
	})
}
