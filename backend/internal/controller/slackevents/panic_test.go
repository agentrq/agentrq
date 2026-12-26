// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package slackevents

import (
	"context"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/recovery/recoverytest"
)

// Each of these panics, having nothing to work with: without its recover the
// test binary ends.
func TestAPanicSweepingIsRecovered(t *testing.T) {
	recoverytest.Want(t, "[slack/events] sweeping old event claims", func() { (&controller{}).sweep(context.Background()) })
}
