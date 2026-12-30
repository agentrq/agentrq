// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package schedule

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/robfig/cron/v3"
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

func TestDueAt(t *testing.T) {
	now := time.Date(2026, 12, 27, 9, 30, 45, 0, time.UTC)
	for spec, want := range map[string]time.Time{
		// The minute now is in counts as due at it.
		"30 9 27 12 *": time.Date(2026, 12, 27, 9, 30, 0, 0, time.UTC),
		"29 9 27 12 *": time.Date(2027, 12, 27, 9, 29, 0, 0, time.UTC),
		"0 9 29 2 *":   time.Date(2028, 2, 29, 9, 0, 0, 0, time.UTC),
	} {
		if got := DueAt(spec, now); got != want.Unix() {
			t.Errorf("DueAt(%q) = %s, want %s", spec, time.Unix(got, 0).UTC(), want)
		}
	}
	for _, spec := range []string{"", "not a schedule", "0 9 31 2 *"} {
		if got := DueAt(spec, now); got != 0 {
			t.Errorf("DueAt(%q) = %d, want 0", spec, got)
		}
	}
}

func TestMissed(t *testing.T) {
	now := time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)
	old := now.Add(-CatchUp - time.Minute)
	const once = "59 8 26 12 *"

	if got := Missed("cron", once, old.Unix(), now); got == nil || !got.Equal(old) {
		t.Errorf("a one-time task due %s is missed since then, got %v", old, got)
	}
	for name, got := range map[string]*time.Time{
		"still within the catch-up": Missed("cron", once, now.Add(-CatchUp).Unix(), now),
		"not yet due":               Missed("cron", once, now.Add(time.Hour).Unix(), now),
		"nothing recorded":          Missed("cron", once, 0, now),
		"a repeating schedule":      Missed("cron", "0 9 * * *", old.Unix(), now),
		"a task that started":       Missed("notstarted", once, old.Unix(), now),
	} {
		if got != nil {
			t.Errorf("%s: missed at %s, want not missed", name, got)
		}
	}
}

// A time zone with nothing after it makes the cron library panic: it is an
// answer in one sentence everywhere a schedule is read.
func TestATimeZoneWithoutFieldsIsRefused(t *testing.T) {
	const want = "invalid cron schedule: a time zone must be followed by 5 fields (minute hour dom month dow)"
	for _, spec := range []string{"TZ=", "CRON_TZ=", "TZ=Europe/Berlin", "CRON_TZ=Europe/Berlin", "TZ=Europe/Berlin ", "TZ=UTC\t0", "TZ= "} {
		if _, err := Parse(spec); err == nil {
			t.Errorf("Parse(%q) took it", spec)
		}
		if err := ValidateCronSyntax(spec); !errors.Is(err, ErrInvalid) || err.Error() != want {
			t.Errorf("ValidateCronSyntax(%q) = %v, want %q", spec, err, want)
		}
		if err := ValidateCronGranularity(spec); !errors.Is(err, ErrInvalid) {
			t.Errorf("ValidateCronGranularity(%q) = %v, want an ErrInvalid", spec, err)
		}
		if due := DueAt(spec, time.Now()); due != 0 {
			t.Errorf("DueAt(%q) = %d, want 0", spec, due)
		}
	}
	for _, spec := range []string{"TZ=Europe/Berlin 0 9 * * *", "CRON_TZ=UTC */5 * * * *", "TZ= 0 9 * * *"} {
		if err := ValidateCronSyntax(spec); err != nil {
			t.Errorf("ValidateCronSyntax(%q) = %v, want it taken", spec, err)
		}
	}
}

// Every refusal is an ErrInvalid, which is what makes it a 400.
func TestARefusedScheduleIsAnErrInvalid(t *testing.T) {
	for _, spec := range []string{"", "nonsense", "* * * * *", "60 * * * *", "0 25 * * *", "TZ=Nowhere/Land 0 9 * * *", "@daily"} {
		if err := ValidateCronGranularity(spec); !errors.Is(err, ErrInvalid) {
			t.Errorf("ValidateCronGranularity(%q) = %v, want an ErrInvalid", spec, err)
		}
	}
	if !errors.Is(ErrMissing, ErrInvalid) || errors.Is(ErrMissing, errUnreadable) {
		t.Error("ErrMissing is an ErrInvalid and nothing else")
	}
}

// Any other panic of the library is a refusal too, and not the caller's.
func TestAPanicOfTheParserIsARefusal(t *testing.T) {
	defer func(f func(string) (cron.Schedule, error)) { parse = f }(parse)
	parse = func(string) (cron.Schedule, error) { panic("slice bounds out of range") }

	if s, err := Parse("0 9 * * *"); s != nil || !errors.Is(err, errUnreadable) {
		t.Errorf("Parse = %v, %v, want errUnreadable", s, err)
	}
	if err := ValidateCronSyntax("0 9 * * *"); !errors.Is(err, ErrInvalid) || err.Error() != "invalid cron schedule: it cannot be read" {
		t.Errorf("ValidateCronSyntax = %v", err)
	}
}

func FuzzParse(f *testing.F) {
	for _, spec := range []string{"TZ=", "CRON_TZ=UTC", "TZ=UTC 0 9 * * *", "0 9 1 1 *", "@daily", "*/0 * * * *", "1-", ", , , , ,"} {
		f.Add(spec)
	}
	f.Fuzz(func(t *testing.T, spec string) {
		if s, err := Parse(spec); (s == nil) == (err == nil) {
			t.Errorf("Parse(%q) = %v, %v, want one of the two", spec, s, err)
		} else if errors.Is(err, errUnreadable) {
			t.Errorf("Parse(%q) panicked in the library", spec)
		}
	})
}

func TestOnce(t *testing.T) {
	at := time.Date(2026, 12, 31, 23, 59, 30, 0, time.FixedZone("east", 3600))
	spec, due := Once(at)
	if spec != "0 23 31 12 *" || !OneTime(spec) || due != DueAt(spec, at) || due != at.Truncate(time.Minute).Add(time.Minute).Unix() {
		t.Errorf("once from %s is %q at %d", at, spec, due)
	}
}
