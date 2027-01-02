// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"testing"
	"time"
)

type countingForkSweeper chan struct{}

func (c countingForkSweeper) TakeBackLeft(context.Context) { c <- struct{}{} }

// It runs again and again, as a fork's machine may come back at any time, and
// ends with its context.
func TestStartForkSweep(t *testing.T) {
	swept := make(countingForkSweeper)
	ctx, cancel := context.WithCancel(context.Background())
	done := startForkSweep(ctx, swept, time.Millisecond, 0)
	for range 2 {
		select {
		case <-swept:
		case <-time.After(5 * time.Second):
			t.Fatal("no sweep ran within 5s, want one every millisecond")
		}
	}
	cancel()
	for {
		select {
		case <-swept: // one that had begun
		case <-done:
			return
		case <-time.After(5 * time.Second):
			t.Fatal("still sweeping")
		}
	}
}
