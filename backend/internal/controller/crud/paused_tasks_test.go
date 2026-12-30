// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/golang/mock/gomock"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	mock_pubsub "github.com/agentrq/agentrq/backend/internal/service/mocks/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/schedule"
)

func TestListPausedTasksNamesWhoMadeThem(t *testing.T) {
	e := newTestController(t)
	const gone, kept = int64(8), int64(9)
	e.repo.EXPECT().CountPausedTasks(gomock.Any(), testUserID).Return(int64(3), nil)
	e.repo.EXPECT().ListPausedTasks(gomock.Any(), testUserID, maxPausedTasks).Return([]base.PausedTask{{Task: model.Task{ID: 1, MadeForUserID: gone, ChangedForUserID: kept}, PausedAt: time.Unix(7, 0)}}, nil)
	e.repo.EXPECT().SystemListUsers(gomock.Any(), []int64{gone, kept}).Return([]model.User{{ID: kept, Name: "K", Email: "k@example.com"}}, nil)
	rs, err := e.controller.ListPausedTasks(t.Context(), entity.ListPausedTasksRequest{UserID: testUserIDStr})
	if err != nil || rs.Total != 3 || len(rs.Tasks) != 1 {
		t.Fatalf("listed %+v, %v", rs, err)
	}
	if got := rs.Tasks[0]; got.Task.ID != 1 || got.PausedAt != time.Unix(7, 0) || got.MadeBy != (entity.PausedTaskPerson{ID: gone}) || got.ChangedBy != (entity.PausedTaskPerson{ID: kept, Name: "K", Email: "k@example.com"}) {
		t.Errorf("listed %+v", got)
	}
}

func TestListPausedTasksFails(t *testing.T) {
	for failing := range 3 {
		e := newTestController(t)
		errs := [3]error{}
		errs[failing] = errors.New("boom")
		e.repo.EXPECT().CountPausedTasks(gomock.Any(), gomock.Any()).Return(int64(0), errs[0])
		e.repo.EXPECT().ListPausedTasks(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, errs[1]).MaxTimes(1)
		e.repo.EXPECT().SystemListUsers(gomock.Any(), gomock.Any()).Return(nil, errs[2]).MaxTimes(1)
		if _, err := e.controller.ListPausedTasks(t.Context(), entity.ListPausedTasksRequest{UserID: testUserIDStr}); !errors.Is(err, errs[failing]) {
			t.Errorf("read %d failed: %v", failing, err)
		}
	}
}

func TestStartPausedTasks(t *testing.T) {
	boom := errors.New("boom")
	for name, tc := range map[string]struct {
		req         entity.StartPausedTasksRequest
		list, start error
		ids         []int64
	}{
		"named":               {req: entity.StartPausedTasksRequest{TaskIDs: []int64{5}}, ids: []int64{5}},
		"all":                 {req: entity.StartPausedTasksRequest{All: true}, ids: []int64{6, 7}},
		"all, not listed":     {req: entity.StartPausedTasksRequest{All: true}, list: boom},
		"the start is failed": {req: entity.StartPausedTasksRequest{TaskIDs: []int64{5}}, ids: []int64{5}, start: boom},
	} {
		t.Run(name, func(t *testing.T) {
			e := newTestController(t)
			var events []entity.CRUDEvent
			c := e.controller.(*controller)
			ps := mock_pubsub.NewMockService(gomock.NewController(t))
			ps.EXPECT().Publish(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, rq pubsub.PublishRequest) (*pubsub.PublishResponse, error) {
				events = append(events, rq.Event.(entity.CRUDEvent))
				return &pubsub.PublishResponse{}, nil
			}).AnyTimes()
			c.pubsub = ps
			tc.req.UserID, tc.req.PersonID = testUserIDStr, "7"
			if tc.req.All {
				e.repo.EXPECT().ListPausedTasks(gomock.Any(), testUserID, maxPausedTasks).Return([]base.PausedTask{{Task: model.Task{ID: 6}}, {Task: model.Task{ID: 7}}}, tc.list)
			}
			if tc.ids != nil {
				var started []model.Task
				for _, id := range tc.ids {
					started = append(started, model.Task{ID: id, WorkspaceID: 1, UserID: testUserID, Status: "cron"})
				}
				e.repo.EXPECT().StartPausedTasks(gomock.Any(), testUserID, int64(7), tc.ids, gomock.Any(), gomock.Any()).
					DoAndReturn(func(_ context.Context, _, _ int64, _ []int64, at time.Time, again func(string, int64, time.Time) (string, int64)) ([]model.Task, error) {
						// The minute it is started in counts, so at 09:00 it is this one.
						if spec, next := again("0 9 * * *", 5, at); spec != "0 9 * * *" || next < at.Truncate(time.Minute).Unix() || next > at.Add(24*time.Hour).Unix() {
							t.Errorf("a repeating schedule goes on as %q at %d, not at its next time", spec, next)
						}
						return started, tc.start
					})
			}
			rs, err := c.StartPausedTasks(t.Context(), tc.req)
			if want := errors.Join(tc.list, tc.start); want != nil {
				if !errors.Is(err, boom) || len(events) != 0 {
					t.Fatalf("got %v with %d events, want boom and none", err, len(events))
				}
				return
			}
			if err != nil || len(rs.Tasks) != len(tc.ids) || len(events) != len(tc.ids) || !events[0].StatusChanged || events[0].ResourceID != tc.ids[0] {
				t.Errorf("started %+v, %v, events %+v", rs, err, events)
			}
		})
	}
}

// A one-time schedule keeps its minute while that is still to come, whatever an
// older server noted for it. One over while it was paused runs in a moment.
func TestAOneTimeScheduleStartedAgain(t *testing.T) {
	now := time.Now()
	soon, soonAt := schedule.Once(now.Add(time.Minute))
	next, nextAt := schedule.Once(now.Add(48 * time.Hour))
	past, pastAt := schedule.Once(now.Add(-48 * time.Hour))
	before, _ := schedule.Once(now.Add(-100 * time.Hour))
	beforeAt := schedule.DueAt(before, now)
	for name, tc := range map[string]struct {
		spec     string
		noted    int64
		want     string
		wantedAt int64
	}{
		"to come":                             {next, nextAt, next, nextAt},
		"to come, none noted":                 {next, 0, next, nextAt},
		"to come, another's minute noted":     {next, pastAt, next, nextAt},
		"over":                                {past, pastAt, soon, soonAt},
		"over, none noted":                    {past, 0, soon, soonAt},
		"over, another's minute noted for it": {past, nextAt, soon, soonAt},
		"to come, its date passed before":     {before, nextAt, before, beforeAt},
	} {
		spec, at := startAgain(tc.spec, tc.noted, now.Add(-72*time.Hour), now)
		if spec != tc.want || at != tc.wantedAt {
			t.Errorf("%s: goes on as %q at %d, want %q at %d", name, spec, at, tc.want, tc.wantedAt)
		}
	}
}

func TestCountPausedTasks(t *testing.T) {
	e := newTestController(t)
	e.repo.EXPECT().CountPausedTasks(gomock.Any(), int64(4)).Return(int64(2), nil)
	if n, err := e.controller.CountPausedTasks(t.Context(), 4); n != 2 || err != nil {
		t.Errorf("counted %d, %v", n, err)
	}
}

// Only starting it again moves a paused task.
func TestAPausedTaskIsLeftAsItIs(t *testing.T) {
	for name, call := range map[string]func(c Controller) error{
		"follow-up": func(c Controller) error {
			_, err := c.FollowUpTask(t.Context(), entity.FollowUpTaskRequest{WorkspaceID: 1, TaskID: 5, UserID: testUserIDStr, Text: "go on"})
			return err
		},
		"hand-off": func(c Controller) error {
			_, err := c.HandOffTask(t.Context(), entity.HandOffTaskRequest{WorkspaceID: 1, TaskID: 5, UserID: testUserIDStr, Agent: "codex"})
			return err
		},
		"schedule": func(c Controller) error {
			_, err := c.UpdateScheduledTask(t.Context(), entity.UpdateScheduledTaskRequest{WorkspaceID: 1, TaskID: 5, UserID: testUserIDStr, Title: "new"})
			return err
		},
		"status": func(c Controller) error {
			_, err := c.UpdateTaskStatus(t.Context(), entity.UpdateTaskStatusRequest{WorkspaceID: 1, TaskID: 5, UserID: testUserIDStr, Status: "ongoing"})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newTestController(t)
			e.repo.EXPECT().GetWorkspace(gomock.Any(), gomock.Any(), gomock.Any()).Return(activeWorkspace(), nil).AnyTimes()
			paused := model.Task{ID: 5, WorkspaceID: 1, UserID: testUserID, Assignee: "agent", Status: "paused"}
			e.repo.EXPECT().GetTaskRow(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(paused, nil).AnyTimes()
			e.repo.EXPECT().GetTask(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(paused, nil).AnyTimes()
			if err := call(e.controller); !errors.Is(err, entity.ErrTaskPaused) {
				t.Errorf("got %v, want ErrTaskPaused", err)
			}
		})
	}
}
