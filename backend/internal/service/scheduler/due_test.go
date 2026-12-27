// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package scheduler

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	mock_idgen "github.com/agentrq/agentrq/backend/internal/service/mocks/idgen"
	mock_repo "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
	"github.com/golang/mock/gomock"
)

// What the database failed to say or take is logged, and asked for again at
// the next tick rather than taken as settled.
func TestDatabaseFailuresLeaveWhatIsOwed(t *testing.T) {
	down := errors.New("database unavailable")
	daily := func(due time.Time) model.Task {
		return model.Task{ID: 1, WorkspaceID: 10, UserID: 1, Status: "cron", CronSchedule: dailyAt(due),
			CronDueAt: due.Unix(), UpdatedAt: due.Add(-day)}
	}
	later := clock.Add(3 * time.Hour)
	for name, c := range map[string]struct {
		task   model.Task
		expect func(*mock_repo.MockRepository, *mock_idgen.MockService)
		logged string
	}{
		"the workspace of a missed run": {daily(later.Add(-day)), func(r *mock_repo.MockRepository, _ *mock_idgen.MockService) {
			r.EXPECT().SystemGetWorkspace(gomock.Any(), int64(10)).Return(model.Workspace{}, down)
		}, "failed to read the workspace of a missed run"},
		"a missed run": {daily(later.Add(-day)), func(r *mock_repo.MockRepository, ids *mock_idgen.MockService) {
			r.EXPECT().SystemGetWorkspace(gomock.Any(), int64(10)).Return(model.Workspace{}, nil)
			r.EXPECT().SystemCheckTaskExists(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(false, down)
		}, "error checking existence"},
		"this minute's run": {daily(clock), func(r *mock_repo.MockRepository, ids *mock_idgen.MockService) {
			r.EXPECT().SystemCheckTaskExists(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(false, nil).Times(2)
			ids.EXPECT().NextID().Return(int64(2))
			r.EXPECT().SystemCreateCronRun(gomock.Any(), gomock.Any()).Return(false, down)
		}, "failed to spawn task"},
		"a drifted tick's run": {model.Task{ID: 1, WorkspaceID: 10, UserID: 1, Status: "cron", CronSchedule: "59 * * * *",
			CronDueAt: clock.Add(-time.Minute).Unix()}, func(r *mock_repo.MockRepository, _ *mock_idgen.MockService) {
			r.EXPECT().SystemCheckTaskExists(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(false, down)
		}, "error checking existence"},
		"when it is due": {daily(later.AddDate(0, 0, -1).Add(day)), func(r *mock_repo.MockRepository, _ *mock_idgen.MockService) {
			r.EXPECT().SystemSetCronDue(gomock.Any(), int64(1), gomock.Any(), gomock.Any()).Return(down).AnyTimes()
		}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			repo, ids := mock_repo.NewMockRepository(ctrl), mock_idgen.NewMockService(ctrl)
			logs := captureLogs(t)
			repo.EXPECT().SystemListTasksByStatus(gomock.Any(), "cron").Return([]model.Task{c.task}, nil)
			// No SystemSetCronDue expectation where a run failed: what is
			// recorded stays.
			c.expect(repo, ids)

			New(repo, ids, eventbus.New(), nil, nil).(*scheduler).tickAt(context.Background(), clock)

			if !strings.Contains(logs.String(), c.logged) {
				t.Errorf("logged %s, want %q", logs.String(), c.logged)
			}
		})
	}
}

// A failure to record when a schedule is due is logged; a schedule that is
// never due, such as 31 February, is left alone.
func TestRecordingDue(t *testing.T) {
	for name, c := range map[string]struct {
		schedule string
		writes   int
		logged   string
	}{
		"the write fails":         {"0 9 * * *", 1, "failed to record when a schedule is due"},
		"a date that never comes": {"0 9 31 2 *", 0, ""},
	} {
		t.Run(name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			repo := mock_repo.NewMockRepository(ctrl)
			logs := captureLogs(t)
			repo.EXPECT().SystemListTasksByStatus(gomock.Any(), "cron").Return([]model.Task{{ID: 1, CronSchedule: c.schedule, UpdatedAt: clock}}, nil)
			repo.EXPECT().SystemSetCronDue(gomock.Any(), int64(1), c.schedule, gomock.Any()).Return(errors.New("down")).Times(c.writes)

			New(repo, nil, eventbus.New(), nil, nil).(*scheduler).tickAt(context.Background(), clock)

			if !strings.Contains(logs.String(), c.logged) || (c.logged == "" && logs.Len() != 0) {
				t.Errorf("logged %s, want %q", logs.String(), c.logged)
			}
		})
	}
}
