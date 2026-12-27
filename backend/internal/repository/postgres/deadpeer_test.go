// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package postgres

import (
	"testing"
	"time"
)

func TestUserTimeout(t *testing.T) {
	for setting, want := range map[string]time.Duration{
		"":      deadPeerTimeout,
		"0":     0,
		"5000":  5 * time.Second,
		"45s":   45 * time.Second,
		" 60 s": time.Minute,
		"5min":  5 * time.Minute,
		"1.5h":  90 * time.Minute,
		"1d":    24 * time.Hour,
		"2m":    deadPeerTimeout,
		"-1":    deadPeerTimeout,
		"-1s":   deadPeerTimeout,
		"later": deadPeerTimeout,
	} {
		if got := userTimeout(setting); got != want {
			t.Errorf("%q: %s, want %s", setting, got, want)
		}
	}
}

func TestProbesComeBeforeAShortTimeout(t *testing.T) {
	for timeout, want := range map[time.Duration][2]time.Duration{
		deadPeerTimeout:  {10 * time.Second, 5 * time.Second},
		time.Hour:        {10 * time.Second, 5 * time.Second},
		12 * time.Second: {4 * time.Second, 2 * time.Second},
		5 * time.Second:  {5 * time.Second / 3, time.Second},
		time.Millisecond: {time.Second, time.Second},
	} {
		if got := dialer(timeout).KeepAliveConfig; got.Idle != want[0] || got.Interval != want[1] || !got.Enable {
			t.Errorf("%s: %+v", timeout, got)
		}
	}
}
