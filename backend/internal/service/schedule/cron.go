// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package schedule

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/robfig/cron/v3"
)

// ValidateCronSyntax validates a standard 5-field cron schedule.
func ValidateCronSyntax(schedule string) error {
	parser := cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)
	if _, err := parser.Parse(schedule); err != nil {
		return fmt.Errorf("invalid cron schedule: %w", err)
	}
	return nil
}

// ValidateCronGranularity validates the stricter agent-created schedule guardrail.
// Agent schedules have hourly-minimum granularity: the minute field must be a
// single fixed integer 0-59, not a wildcard, step, range, or comma-list.
func ValidateCronGranularity(schedule string) error {
	fields := strings.Fields(schedule)
	if len(fields) != 5 {
		return fmt.Errorf("cron schedule must have exactly 5 fields (minute hour dom month dow)")
	}

	minuteField := fields[0]
	if minuteField == "*" ||
		strings.Contains(minuteField, "/") ||
		strings.Contains(minuteField, "-") ||
		strings.Contains(minuteField, ",") {
		return fmt.Errorf("cron schedule granularity too fine: minute field must be a single fixed value (0-59), not %q - only hourly or coarser schedules are allowed", minuteField)
	}

	minute, err := strconv.Atoi(minuteField)
	if err != nil || minute < 0 || minute > 59 {
		return fmt.Errorf("cron schedule minute field must be a valid integer between 0 and 59, got %q", minuteField)
	}

	return ValidateCronSyntax(schedule)
}

// OneTime reports whether a 5-field schedule runs once: only when BOTH
// day-of-month and month are fixed (e.g. "0 9 1 1 *"), matching the frontend
// contract (useCron.js and the task-form generators). A fixed month with a
// wildcard day-of-month (e.g. "0 9 * 6 *", every day in June) repeats.
func OneTime(schedule string) bool {
	parts := strings.Fields(schedule)
	return len(parts) == 5 && parts[2] != "*" && parts[3] != "*"
}

// Repeats reports whether schedule makes a task of each run; no schedule, and
// one that runs once, as the task itself, do not.
func Repeats(schedule string) bool { return schedule != "" && !OneTime(schedule) }
