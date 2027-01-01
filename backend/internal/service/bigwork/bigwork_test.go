// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package bigwork

import (
	"context"
	"runtime/debug"
	"testing"
	"time"
)

func TestTurnsAreHeldByOneAtATime(t *testing.T) {
	turns := New(1)
	leave, ok := turns.Take(context.Background(), 0)
	if !ok {
		t.Fatal("a free place was not given")
	}
	if _, ok := turns.Take(context.Background(), time.Millisecond); ok {
		t.Error("one place was given twice")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, ok := turns.Take(ctx, 0); ok {
		t.Error("one place was given to who had left")
	}
	leave()
	if leave, ok := turns.Take(context.Background(), time.Minute); !ok {
		t.Error("a place given up was not given again")
	} else {
		leave()
	}
}

func TestLighterPutsTheSettingBack(t *testing.T) {
	before := debug.SetGCPercent(77)
	defer debug.SetGCPercent(before)
	done := Lighter()
	if now := debug.SetGCPercent(gcPercent); now != gcPercent {
		t.Errorf("garbage grows to %d%%, want %d%%", now, gcPercent)
	}
	done()
	if now := debug.SetGCPercent(77); now != 77 {
		t.Errorf("garbage grows to %d%% after it, want what it was", now)
	}
}
