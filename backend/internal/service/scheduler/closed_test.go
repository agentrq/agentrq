// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package scheduler

import (
	"context"
	"slices"
	"testing"
	"time"
)

// A closed account's schedules make no run, and what came due meanwhile is
// made up once it is open, as after a server was away.
func TestSchedulesOfAClosedAccount(t *testing.T) {
	due := clock.Add(3 * time.Hour)
	before := due.Add(-2 * day)
	for _, d := range dialects(t) {
		for name, c := range map[string]struct {
			schedule string
			// opened is the tick the account is open again at.
			opened  time.Time
			started bool
			runs    []string
		}{
			"a one-time one, opened within a day": {schedule: at(due), opened: due.Add(5 * time.Hour), started: true},
			"a one-time one, opened a week later": {schedule: at(due), opened: due.Add(7 * day)},
			"a daily one": {schedule: dailyAt(due), opened: due.Add(2*day + 5*time.Hour),
				runs: []string{due.Add(2 * day).Format(time.RFC3339)}},
		} {
			t.Run(d.name+"/"+name, func(t *testing.T) {
				s := newServer(t, d)
				s.saved(t, c.schedule, before, due)
				closed := true
				s.s.closed = func(userID int64) bool { return closed && userID == s.task(t).UserID }

				s.s.tickAt(context.Background(), due)
				if got := s.task(t); got.Status != "cron" || got.CronDueAt != due.Unix() || len(s.runs(t)) != 0 {
					t.Fatalf("closed, yet %s, due %d, runs %v", got.Status, got.CronDueAt, s.runs(t))
				}

				closed = false
				s.s.tickAt(context.Background(), c.opened)
				if started := s.task(t).Status == "notstarted"; started != c.started {
					t.Errorf("started %v, want %v", started, c.started)
				}
				if runs := s.runs(t); !slices.Equal(runs, c.runs) {
					t.Errorf("runs %v, want %v", runs, c.runs)
				}
			})
		}
	}
}
