// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package scheduler

import (
	"context"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"

	"github.com/agentrq/agentrq/backend/internal/service/recovery/recoverytest"
)

// Each of these panics, having nothing to work with: without its recover the
// test binary ends.
func TestAPanicSchedulingIsRecovered(t *testing.T) {
	s := &scheduler{}
	recoverytest.Want(t, "scheduler: reading the schedules", func() { s.tick(context.Background()) })
	recoverytest.Want(t, "scheduler: starting a scheduled task", func() {
		s.spawn(context.Background(), model.Task{CronSchedule: "* * * * *"}, time.Now())
	})
}
