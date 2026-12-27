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

// A schedule runs once only when it names one minute of one date; every other
// shape comes round again, and makes a task a run.
func TestOneTimeAndRepeats(t *testing.T) {
	once, repeats := "once", "repeats"
	for schedule, want := range map[string]string{
		"30 14 25 4 *":  once,
		"5 9 1 JAN *":   once,
		"5 9 1 jan *":   once,
		"05 09 01 04 *": once,
		"0 9 1 1 ?":     once,
		// The next 29 February, once.
		"0 9 29 2 *": once,

		"0 9 * 6 *":   repeats,
		"0 9 1 * *":   repeats,
		"0 9 * * 1":   repeats,
		"0 9 * * MON": repeats,
		// Steps, lists and ranges of a month or a day.
		"0 9 1 */3 *":      repeats,
		"0 9 1 1/3 *":      repeats,
		"0 9 1 1,4,7,10 *": repeats,
		"0 9 1 1-3 *":      repeats,
		"0 9 1 JAN-MAR *":  repeats,
		"0 9 1 JAN,APR *":  repeats,
		"0 9 */5 1 *":      repeats,
		"0 9 1,15 1 *":     repeats,
		"0 9 1-7 1 *":      repeats,
		"0 9 ? 1 *":        repeats,
		// Both day fields: either day runs it.
		"0 9 1 1 MON": repeats,
		"0 9 1 1 1":   repeats,
		// More than one minute of the date.
		"0 */2 1 1 *":  repeats,
		"0 9,17 1 1 *": repeats,
		"*/15 9 1 1 *": repeats,
		"* 9 1 1 *":    repeats,
		"0 * 1 1 *":    repeats,
	} {
		if err := ValidateCronSyntax(schedule); err != nil {
			t.Errorf("%q: %v", schedule, err)
		}
		if OneTime(schedule) != (want == once) || Repeats(schedule) != (want == repeats) {
			t.Errorf("%q: once %v, repeats %v; want it %s", schedule, OneTime(schedule), Repeats(schedule), want)
		}
	}
	for _, none := range []string{"", "0 9 1 1", "nonsense"} {
		if OneTime(none) {
			t.Errorf("%q is taken to run once", none)
		}
	}
	if Repeats("") {
		t.Error("no schedule repeats")
	}
}
