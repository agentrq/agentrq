// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
package agentlink

import (
	"strings"
	"testing"
	"time"
)

func TestCutTurnSince(t *testing.T) {
	at := time.Now()
	for name, c := range map[string]struct {
		turn CutTurn
		want time.Time
	}{
		"its message, with no more known": {CutTurn{StartedAt: at}, at},
		"its prompt, once it waited":      {CutTurn{StartedAt: at, PromptedAt: at.Add(time.Second)}, at.Add(time.Second)},
		"the last carry-on":               {CutTurn{StartedAt: at, PromptedAt: at.Add(1), CarriedOnAt: at.Add(time.Minute)}, at.Add(time.Minute)},
		"never an older turn's prompt":    {CutTurn{StartedAt: at, PromptedAt: at.Add(-time.Second)}, at},
	} {
		if got := c.turn.Since(); !got.Equal(c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

func TestCallKey(t *testing.T) {
	long := strings.Repeat("é", 256)
	if CallKey("c1") != "c1" || CallKey(long[:510]) != long[:510] {
		t.Error("an id that fits is changed")
	}
	if a, b := CallKey(long), CallKey(long+"x"); a == b || len(a) > 255 || a != CallKey(long) {
		t.Errorf("long ids are kept as %q and %q", a, b)
	}
}
