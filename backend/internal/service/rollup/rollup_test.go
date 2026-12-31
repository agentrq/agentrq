// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package rollup

import (
	"testing"
	"time"
)

func TestMissed(t *testing.T) {
	now := time.Date(2026, 3, 2, 10, 7, 0, 0, time.UTC)
	for name, tc := range map[string]struct {
		key, layout string
		step        time.Duration
		want        int
		first       string
	}{
		"none before the first":  {"", "2006-01-02T15", time.Hour, 0, ""},
		"none missed":            {"2026-03-02T09", "2006-01-02T15", time.Hour, 0, ""},
		"hours":                  {"2026-03-02T06", "2006-01-02T15", time.Hour, 3, "2026-03-02T07"},
		"a day, not today":       {"2026-02-28", "2006-01-02", 24 * time.Hour, 1, "2026-03-01"},
		"no more than the bound": {"2001-01-01T00", "2006-01-02T15", time.Hour, most, "2001-01-01T01"},
	} {
		got := Missed(tc.key, tc.layout, tc.step, now)
		if len(got) != tc.want || len(got) > 0 && got[0].Format(tc.layout) != tc.first {
			t.Errorf("%s: %d periods, %v", name, len(got), got)
		}
	}
}
