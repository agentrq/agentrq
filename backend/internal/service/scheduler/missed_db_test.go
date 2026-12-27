// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package scheduler

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/golang/mock/gomock"
)

// at is the schedule of one minute of one date, t's.
func at(t time.Time) string {
	return fmt.Sprintf("%d %d %d %d *", t.Minute(), t.Hour(), t.Day(), int(t.Month()))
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

// A schedule whose minute passed with no server running is made up when one
// is back.
func TestMissedMinuteIsMadeUp(t *testing.T) {
	for _, d := range dialects(t) {
		t.Run(d.name+"/one-time", func(t *testing.T) {
			db := freshDB(t, d)
			due := time.Now().UTC().Truncate(time.Minute).Add(-time.Hour)
			seedTemplate(t, db, 1, at(due))
			// Set the day before it was due, and not written since.
			before := due.Add(-24 * time.Hour)
			if err := db.Model(&model.Task{ID: 1}).UpdateColumns(map[string]any{"created_at": before, "updated_at": before}).Error; err != nil {
				t.Fatal(err)
			}

			in := newInstance(t, gomock.NewController(t), base.New(testConn{db}), 1, eventbus.New())
			in.s.tick(context.Background())

			var got model.Task
			db.First(&got, 1)
			if got.Status != "notstarted" {
				t.Errorf("status %q, want the task started an hour late", got.Status)
			}
		})
	}
}
