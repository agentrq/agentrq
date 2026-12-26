// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package telemetryaggregator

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
	for in, run := range map[string]func(context.Context, time.Time){
		"telemetryaggregator: runHourly":  a.runHourly,
		"telemetryaggregator: runDaily":   a.runDaily,
		"telemetryaggregator: runMonthly": a.runMonthly,
	} {
		recoverytest.Want(t, in, func() { run(context.Background(), time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)) })
	}
}
