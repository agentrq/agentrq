// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package scheduler

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/golang/mock/gomock"
	"gorm.io/gorm"
)

const day = 24 * time.Hour

// clock is the minute the server is back.
var clock = time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)

// at is the schedule of one minute of one date, t's.
func at(t time.Time) string {
	return fmt.Sprintf("%d %d %d %d *", t.Minute(), t.Hour(), t.Day(), int(t.Month()))
}

// dailyAt is the schedule of t's time of day.
func dailyAt(t time.Time) string { return fmt.Sprintf("%d %d * * *", t.Minute(), t.Hour()) }

// server is one instance over a database with a workspace in use, 10, an
// archived one, 20, and one schedule, task 1.
type server struct {
	*instance
	db *gorm.DB
}

func newServer(t *testing.T, d dialect) server {
	t.Helper()
	db := freshDB(t, d)
	if err := db.Migrator().DropTable(&model.Workspace{}); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Workspace{}); err != nil {
		t.Fatal(err)
	}
	archived := clock.Add(-30 * day)
	for _, w := range []model.Workspace{{ID: 10, UserID: 1}, {ID: 20, UserID: 1, ArchivedAt: &archived}} {
		if err := db.Create(&w).Error; err != nil {
			t.Fatal(err)
		}
	}
	return server{newInstance(t, gomock.NewController(t), base.New(testConn{db}), 1, eventbus.New()), db}
}

// saved is task 1 as a person left it: a schedule written at written, with due
// recorded unless it is zero, as a server that keeps none leaves it.
func (s server) saved(t *testing.T, schedule string, written, due time.Time, change ...map[string]any) {
	t.Helper()
	seedTemplate(t, s.db, 1, schedule)
	columns := map[string]any{"created_at": written, "updated_at": written}
	if !due.IsZero() {
		columns["cron_due_at"] = due.Unix()
	}
	for _, c := range change {
		for k, v := range c {
			columns[k] = v
		}
	}
	if err := s.db.Model(&model.Task{ID: 1}).UpdateColumns(columns).Error; err != nil {
		t.Fatal(err)
	}
}

func (s server) task(t *testing.T) (got model.Task) {
	t.Helper()
	if err := s.db.First(&got, 1).Error; err != nil {
		t.Fatal(err)
	}
	return got
}

// runs are the scheduled minutes of the runs made of task 1.
func (s server) runs(t *testing.T) (got []string) {
	t.Helper()
	var tasks []model.Task
	if err := s.db.Where("parent_id = ?", 1).Order("created_at").Find(&tasks).Error; err != nil {
		t.Fatal(err)
	}
	for _, run := range tasks {
		got = append(got, run.CreatedAt.UTC().Format(time.RFC3339))
	}
	return got
}

// A one-time schedule that came due with no server running starts when one is
// back, up to a day late; later than that it stays a schedule that was missed.
func TestOneTimeAfterTheServerWasAway(t *testing.T) {
	due := clock.Add(-time.Hour)
	before := due.Add(-day)
	for _, d := range dialects(t) {
		for name, c := range map[string]struct {
			due, written, recorded time.Time
			change                 map[string]any
			// started is the minute the task is dated, zero for one not started.
			started time.Time
		}{
			"an hour late":                   {due: due, written: before, recorded: due, started: due},
			"saved before anything was kept": {due: due, written: before, started: due},
			"a day late":                     {due: clock.Add(-day), written: before.Add(-day), recorded: clock.Add(-day), started: clock.Add(-day)},
			"more than a day late":           {due: clock.Add(-day - time.Minute), written: before.Add(-day), recorded: clock.Add(-day - time.Minute)},
			"long ago, nothing kept":         {due: clock.Add(-40 * day), written: clock.Add(-41 * day)},
			// The same minute a year on: missed, not started a year late.
			"the date come round again": {due: clock, written: clock.AddDate(-2, 0, 0), recorded: clock.AddDate(-1, 0, 0)},
			// A title given since: it is still owed, and not put off a year.
			"written since it was due":    {due: due, written: clock.Add(-time.Minute), recorded: due, started: due},
			"missed and written since":    {due: clock.Add(-3 * day), written: clock.Add(-time.Hour), recorded: clock.Add(-3 * day)},
			"switched off":                {due: due, written: before, change: map[string]any{"status": "notstarted"}},
			"in an archived workspace":    {due: due, written: before, recorded: due, change: map[string]any{"workspace_id": 20}},
			"in a deleted workspace":      {due: due, written: before, recorded: due, change: map[string]any{"workspace_id": 30}},
			"on time, archived as before": {due: clock, written: before, recorded: clock, change: map[string]any{"workspace_id": 20}, started: clock},
			"a tick late":                 {due: clock.Add(-time.Minute), written: before, recorded: clock.Add(-time.Minute), started: clock.Add(-time.Minute)},
			"not yet due":                 {due: clock.Add(time.Hour), written: before},
			// An older server moved it to an earlier time than the one kept.
			"changed by an older server": {due: due, written: before, recorded: clock.Add(5 * day), started: due},
		} {
			t.Run(d.name+"/"+name, func(t *testing.T) {
				s := newServer(t, d)
				s.saved(t, at(c.due), c.written, c.recorded, c.change)

				s.s.tickAt(context.Background(), clock)
				s.s.tickAt(context.Background(), clock.Add(time.Minute))

				got := s.task(t)
				if c.started.IsZero() {
					if got.CronSchedule != at(c.due) || s.published.Load() != 0 {
						t.Fatalf("status %q, schedule %q, %d announcements; want it left as it was", got.Status, got.CronSchedule, s.published.Load())
					}
					return
				}
				if got.Status != "notstarted" || got.CronSchedule != "" || got.CronDueAt != 0 || !got.CreatedAt.Equal(c.started) || s.published.Load() != 1 {
					t.Fatalf("status %q, schedule %q, due %d, dated %v, %d announcements; want it started once, dated %v",
						got.Status, got.CronSchedule, got.CronDueAt, got.CreatedAt.UTC(), s.published.Load(), c.started)
				}
				if runs := s.runs(t); len(runs) != 0 {
					t.Errorf("a one-time task made runs %v", runs)
				}
			})
		}
	}
}

// A repeating schedule makes one run for all it missed, and only while its
// next regular run is more than an hour away.
func TestRepeatingAfterTheServerWasAway(t *testing.T) {
	soon := clock.Add(30 * time.Minute)
	later := clock.Add(3 * time.Hour)
	longAgo := clock.Add(-30 * day)
	for _, d := range dialects(t) {
		for name, c := range map[string]struct {
			schedule string
			// written is when the schedule was last written, longAgo if zero.
			written, recorded time.Time
			change            map[string]any
			open              string
			runs              []time.Time
			// next is when it is due afterwards.
			next time.Time
		}{
			"three days of a daily one": {schedule: dailyAt(later), recorded: later.Add(-3 * day),
				runs: []time.Time{later.Add(-day)}, next: later},
			"one missed run": {schedule: dailyAt(later), recorded: later.Add(-day),
				runs: []time.Time{later.Add(-day)}, next: later},
			"the next one near":              {schedule: dailyAt(soon), recorded: soon.Add(-day), next: soon},
			"an hourly one":                  {schedule: "30 * * * *", recorded: clock.Add(-90 * time.Minute), next: soon},
			"a run still open":               {schedule: dailyAt(later), recorded: later.Add(-day), open: "ongoing", next: later},
			"saved before anything was kept": {schedule: dailyAt(later), next: later},
			"switched off":                   {schedule: dailyAt(later), recorded: later.Add(-day), change: map[string]any{"status": "rejected"}},
			// Off and on again, by a server that keeps nothing: it was off
			// at the minute it seems to have missed.
			"written since it was due":   {schedule: dailyAt(later), written: clock.Add(-time.Hour), recorded: later.Add(-day), next: later},
			"changed by an older server": {schedule: dailyAt(later), recorded: soon.Add(-day), next: later},
			"in an archived workspace":   {schedule: dailyAt(later), recorded: later.Add(-day), change: map[string]any{"workspace_id": 20}, next: later},
			"in a deleted workspace":     {schedule: dailyAt(later), recorded: later.Add(-day), change: map[string]any{"workspace_id": 30}, next: later},
			"this minute": {schedule: dailyAt(clock), recorded: clock.Add(-2 * day),
				runs: []time.Time{clock}, next: clock.Add(day)},
			"a tick that drifted past it": {schedule: "59 * * * *", recorded: clock.Add(-time.Minute),
				runs: []time.Time{clock.Add(-time.Minute)}, next: clock.Add(59 * time.Minute)},
			"a quarterly one": {schedule: "0 9 1 */3 *", recorded: time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC), written: time.Date(2025, 12, 1, 0, 0, 0, 0, time.UTC),
				runs: []time.Time{time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)}, next: time.Date(2026, 4, 1, 9, 0, 0, 0, time.UTC)},
		} {
			t.Run(d.name+"/"+name, func(t *testing.T) {
				s := newServer(t, d)
				written := c.written
				if written.IsZero() {
					written = longAgo
				}
				s.saved(t, c.schedule, written, c.recorded, c.change)
				if c.open != "" {
					open := model.Task{ID: 2, UserID: 1, WorkspaceID: 10, ParentID: 1, Status: c.open, CreatedAt: longAgo}
					if err := s.db.Create(&open).Error; err != nil {
						t.Fatal(err)
					}
				}

				s.s.tickAt(context.Background(), clock)
				s.s.tickAt(context.Background(), clock.Add(time.Minute))

				var want []string
				if c.open != "" {
					want = append(want, longAgo.Format(time.RFC3339))
				}
				for _, run := range c.runs {
					want = append(want, run.Format(time.RFC3339))
				}
				if got := s.runs(t); fmt.Sprint(got) != fmt.Sprint(want) {
					t.Errorf("runs %v, want %v", got, want)
				}
				if int(s.published.Load()) != len(c.runs) {
					t.Errorf("%d announcements, want %d", s.published.Load(), len(c.runs))
				}
				got := s.task(t)
				if got.CronSchedule != c.schedule || !got.UpdatedAt.Equal(written) {
					t.Errorf("schedule %q, updated %v; want the schedule left as it was", got.CronSchedule, got.UpdatedAt.UTC())
				}
				if !c.next.IsZero() && got.CronDueAt != c.next.Unix() {
					t.Errorf("due %v, want %v", time.Unix(got.CronDueAt, 0).UTC(), c.next)
				}
			})
		}
	}
}

// A schedule that names its time zone is made up at its local time across the
// change to summer time.
func TestMissedRunAcrossSummerTime(t *testing.T) {
	for _, d := range dialects(t) {
		t.Run(d.name, func(t *testing.T) {
			s := newServer(t, d)
			// 09:00 in Paris is 08:00 UTC on 27 March 2027, 07:00 UTC from the 28th.
			due := time.Date(2027, 3, 27, 8, 0, 0, 0, time.UTC)
			s.saved(t, "CRON_TZ=Europe/Paris 0 9 * * *", due.Add(-day), due)

			s.s.tickAt(context.Background(), time.Date(2027, 3, 28, 7, 30, 0, 0, time.UTC))

			if got, want := s.runs(t), []string{"2027-03-28T07:00:00Z"}; fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("runs %v, want %v", got, want)
			}
		})
	}
}

// Several servers on one database, back at the same time, start what was
// missed once.
func TestServersBackTogether(t *testing.T) {
	due := clock.Add(-time.Hour)
	for _, d := range dialects(t) {
		for name, c := range map[string]struct {
			schedule string
			runs     int
		}{"a one-time schedule": {at(due), 0}, "a repeating one": {dailyAt(due), 1}} {
			t.Run(d.name+"/"+name, func(t *testing.T) {
				a := newServer(t, d)
				b := newInstance(t, gomock.NewController(t), lateCheck{base.New(testConn{d.open(t)})}, 2, eventbus.New())
				c2 := newInstance(t, gomock.NewController(t), lateCheck{base.New(testConn{d.open(t)})}, 3, eventbus.New())
				a.saved(t, c.schedule, due.Add(-2*day), due)

				var wg sync.WaitGroup
				for _, s := range []*scheduler{a.s, b.s, c2.s} {
					wg.Go(func() { s.tickAt(context.Background(), clock) })
				}
				wg.Wait()

				if n := a.published.Load() + b.published.Load() + c2.published.Load(); n != 1 {
					t.Errorf("%d servers announced it, want 1", n)
				}
				if got := a.runs(t); len(got) != c.runs {
					t.Errorf("runs %v, want %d", got, c.runs)
				}
				if started := a.task(t).Status == "notstarted"; started != (c.runs == 0) {
					t.Errorf("status %q", a.task(t).Status)
				}
			})
		}
	}
}

// A one-time task given a new time while the scheduler holds the old one, in
// the old one's minute, keeps the new time and does not start.
func TestNewTimeInTheOldMinuteIsKept(t *testing.T) {
	for _, d := range dialects(t) {
		t.Run(d.name, func(t *testing.T) {
			db := freshDB(t, d)
			repo := base.New(testConn{db})
			read := seedTemplate(t, db, 1, "0 9 1 1 *")
			if err := db.Model(&model.Task{ID: 1}).Update("cron_schedule", "0 10 1 1 *").Error; err != nil {
				t.Fatal(err)
			}

			in := newInstance(t, gomock.NewController(t), repo, 1, eventbus.New())
			in.s.spawn(context.Background(), read, spawnAt)

			var got model.Task
			db.First(&got, 1)
			if got.Status != "cron" || got.CronSchedule != "0 10 1 1 *" || in.published.Load() != 0 {
				t.Errorf("status %q, schedule %q, %d announcements; want the new time kept and nothing started",
					got.Status, got.CronSchedule, in.published.Load())
			}
		})
	}
}
