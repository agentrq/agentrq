// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package schedule

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/robfig/cron/v3"
)

type err string

func (e err) Error() string { return string(e) }

// ErrInvalid is any schedule that is refused; the error's text says why, for
// whoever sent it.
const ErrInvalid err = "invalid cron schedule"

// refusal is an ErrInvalid with a text of its own.
type refusal string

func (r refusal) Error() string { return string(r) }

func (r refusal) Is(target error) bool { return target == ErrInvalid }

// ErrMissing refuses a scheduled task with no schedule.
const ErrMissing refusal = "cronSchedule is required for a scheduled task"

const (
	errNoFields   err = "a time zone must be followed by 5 fields (minute hour dom month dow)"
	errUnreadable err = "it cannot be read"
)

// ValidateCronSyntax validates a standard 5-field cron schedule.
func ValidateCronSyntax(schedule string) error {
	if _, err := Parse(schedule); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	return nil
}

// ValidateCronGranularity validates the stricter agent-created schedule guardrail.
// Agent schedules have hourly-minimum granularity: the minute field must be a
// single fixed integer 0-59, not a wildcard, step, range, or comma-list.
func ValidateCronGranularity(schedule string) error {
	fields := strings.Fields(schedule)
	if len(fields) != 5 {
		return refusal("cron schedule must have exactly 5 fields (minute hour dom month dow)")
	}

	minuteField := fields[0]
	if minuteField == "*" ||
		strings.Contains(minuteField, "/") ||
		strings.Contains(minuteField, "-") ||
		strings.Contains(minuteField, ",") {
		return refusal(fmt.Sprintf("cron schedule granularity too fine: minute field must be a single fixed value (0-59), not %q - only hourly or coarser schedules are allowed", minuteField))
	}

	minute, err := strconv.Atoi(minuteField)
	if err != nil || minute < 0 || minute > 59 {
		return refusal(fmt.Sprintf("cron schedule minute field must be a valid integer between 0 and 59, got %q", minuteField))
	}

	return ValidateCronSyntax(schedule)
}

// Parse reads a 5-field schedule as the scheduler runs it: in UTC, unless it
// names a time zone of its own. The library panics on some it cannot read, so
// this is the one place that calls it: a panic there is an error here.
func Parse(spec string) (s cron.Schedule, err error) {
	defer func() {
		if recover() != nil {
			s, err = nil, errUnreadable
		}
	}()
	if strings.HasPrefix(spec, "TZ=") || strings.HasPrefix(spec, "CRON_TZ=") {
		if _, fields, _ := strings.Cut(spec, " "); strings.TrimSpace(fields) == "" {
			return nil, errNoFields
		}
	}
	return parse(spec)
}

var parse = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow).Parse

// OneTime reports whether a schedule runs once: it names one minute of one
// date, that is a single minute, hour, day and month and any day of the week,
// as "0 9 1 1 *" does. A step, list or range in any of them comes round again,
// and so does a day of the week beside the date, which cron reads as "either".
// useCron.js holds the pages to the same rule.
func OneTime(schedule string) bool {
	f := strings.Fields(schedule)
	if len(f) != 5 || (f[4] != "*" && f[4] != "?") {
		return false
	}
	for _, v := range f[:3] {
		if _, err := strconv.Atoi(v); err != nil {
			return false
		}
	}
	_, err := strconv.Atoi(f[3])
	return err == nil || slices.Contains(monthNames, strings.ToLower(f[3]))
}

var monthNames = []string{"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"}

// Repeats reports whether schedule makes a task of each run; no schedule, and
// one that runs once, as the task itself, do not.
func Repeats(schedule string) bool { return schedule != "" && !OneTime(schedule) }

// CatchUp is how late a one-time schedule still starts, when no server ran at
// its minute. Later than this it is missed.
const CatchUp = 24 * time.Hour

// Due is the first minute at or after t's that s is due, zero when none is.
func Due(s cron.Schedule, t time.Time) time.Time {
	return s.Next(t.UTC().Truncate(time.Minute).Add(-time.Second))
}

// DueAt is Due for spec as Unix seconds, and 0 when it is never due.
func DueAt(spec string, t time.Time) int64 {
	s, err := Parse(spec)
	if err != nil {
		return 0
	}
	if due := Due(s, t); !due.IsZero() {
		return due.Unix()
	}
	return 0
}

// Once is the schedule that runs once, at the first minute after t's, and that
// minute as Unix seconds.
func Once(t time.Time) (string, int64) {
	at := t.UTC().Truncate(time.Minute).Add(time.Minute)
	return fmt.Sprintf("%d %d %d %d *", at.Minute(), at.Hour(), at.Day(), int(at.Month())), at.Unix()
}

// Missed is when a one-time task that was never started was due, or nil: it is
// still a schedule, and dueAt, its due minute in Unix seconds, is more than
// CatchUp before now.
func Missed(status, spec string, dueAt int64, now time.Time) *time.Time {
	if status != "cron" || dueAt == 0 || !OneTime(spec) {
		return nil
	}
	due := time.Unix(dueAt, 0).UTC()
	if now.Sub(due) <= CatchUp {
		return nil
	}
	return &due
}
