// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

type secretRequestSweeper struct {
	runs atomic.Int32
	err  error
}

func (s *secretRequestSweeper) DeleteSecretRequestsBefore(context.Context, time.Time) error {
	s.runs.Add(1)
	return s.err
}

// The sweep runs on every tick, a failed run does not stop it, and it stops
// with its context.
func TestTheSecretRequestSweepRunsUntilStopped(t *testing.T) {
	for _, err := range []error{nil, errors.New("database unavailable")} {
		ctx, cancel := context.WithCancel(context.Background())
		s := &secretRequestSweeper{err: err}
		startSecretRequestSweep(ctx, s, time.Millisecond)
		deadline := time.Now().Add(5 * time.Second)
		for s.runs.Load() < 3 && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		if s.runs.Load() < 3 {
			t.Fatalf("the sweep ran %d times, want at least 3", s.runs.Load())
		}
		cancel()
		time.Sleep(20 * time.Millisecond)
		stopped := s.runs.Load()
		time.Sleep(20 * time.Millisecond)
		if s.runs.Load() != stopped {
			t.Errorf("the sweep kept running after its context ended")
		}
	}
}
