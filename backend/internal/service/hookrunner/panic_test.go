// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package hookrunner

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/service/recovery"

	"github.com/agentrq/agentrq/backend/internal/service/recovery/recoverytest"
)

// Each of these panics, having nothing to work with: without its recover the
// test binary ends.
func TestAPanicCompilingIsAnError(t *testing.T) {
	recoverytest.Want(t, "hooks: compiling a hook", func() {
		if _, err := (&service{}).load(context.Background(), Module{}); !errors.Is(err, recovery.ErrPanicked) {
			t.Errorf("load = %v", err)
		}
	})
}

func TestARunNothingTimesAnyMoreIsCutShort(t *testing.T) {
	s := &service{wallTimeout: time.Minute, cpuClock: func() (func() time.Duration, bool) { return nil, true }}
	recoverytest.Want(t, "hooks: timing a run", func() {
		ctx, stop := s.limit(context.Background())
		defer stop()
		<-ctx.Done()
		if cause := context.Cause(ctx); !errors.Is(cause, recovery.ErrPanicked) {
			t.Errorf("cause = %v", cause)
		}
	})
}
