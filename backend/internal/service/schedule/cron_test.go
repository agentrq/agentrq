// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package schedule

import (
	"strings"
	"testing"
)

func TestValidateCronGranularity(t *testing.T) {
	validCases := []string{
		"0 * * * *",
		"30 * * * *",
		"0 9 * * *",
		"0 9 * * 1",
		"0 9 1 * *",
		"59 23 * * *",
		"0 */2 * * *",
		"30 9 * * 1-5",
		"30 14 25 4 *",
		"5 9 1 1 *",
	}

	for _, s := range validCases {
		if err := ValidateCronGranularity(s); err != nil {
			t.Errorf("expected valid for %q, got error: %v", s, err)
		}
	}

	invalidCases := []struct {
		schedule string
		errFrag  string
	}{
		{"* * * * *", "granularity too fine"},
		{"*/5 * * * *", "granularity too fine"},
		{"*/15 * * * *", "granularity too fine"},
		{"0,30 * * * *", "granularity too fine"},
		{"0-5 * * * *", "granularity too fine"},
		{"60 * * * *", "must be a valid integer"},
		{"abc * * * *", "must be a valid integer"},
		{"not-a-cron", "must have exactly 5 fields"},
	}

	for _, tc := range invalidCases {
		if err := ValidateCronGranularity(tc.schedule); err == nil {
			t.Errorf("expected error for %q, got nil", tc.schedule)
		} else if !strings.Contains(err.Error(), tc.errFrag) {
			t.Errorf("expected error containing %q for %q, got: %v", tc.errFrag, tc.schedule, err)
		}
	}
}

func TestValidateCronSyntax_AllowsSubHourlySchedules(t *testing.T) {
	validCases := []string{
		"* * * * *",
		"*/5 * * * *",
		"*/15 * * * *",
		"0,30 * * * *",
		"0-5 * * * *",
	}

	for _, s := range validCases {
		if err := ValidateCronSyntax(s); err != nil {
			t.Errorf("expected syntax-valid cron %q, got error: %v", s, err)
		}
	}
}

// Only a fixed day and month run once; each other schedule makes a task a run.
func TestOneTimeAndRepeats(t *testing.T) {
	for schedule, want := range map[string]struct{ once, repeats bool }{
		"":             {false, false},
		"30 14 25 4 *": {true, false},
		"0 9 * 6 *":    {false, true},
		"0 9 1 * *":    {false, true},
		"0 9 * * 1":    {false, true},
	} {
		if once, repeats := OneTime(schedule), Repeats(schedule); once != want.once || repeats != want.repeats {
			t.Errorf("%q: once %v, repeats %v; want %+v", schedule, once, repeats, want)
		}
	}
}
