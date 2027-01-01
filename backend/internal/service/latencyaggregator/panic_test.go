// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package latencyaggregator

import (
	"context"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/service/recovery/recoverytest"
)

// Each of these panics, having nothing to work with: without its recover the
// test binary ends.
func TestAPanicAggregatingIsRecovered(t *testing.T) {
	a := &aggregator{}
	recoverytest.Want(t, "latencyaggregator: run", func() {
		a.run(context.Background(), "", "", time.Time{}, time.Time{}, nil)
	})
	recoverytest.Want(t, "latencyaggregator: backfill", func() { a.backfill(context.Background()) })
	recoverytest.Want(t, "latencyaggregator: moveForkStatistics", func() { a.moveForkStatistics(context.Background()) })
}
