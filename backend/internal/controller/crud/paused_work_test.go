// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/golang/mock/gomock"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

func TestListPausedWorkNamesWhatItIsAndWhose(t *testing.T) {
	now := time.Unix(1000, 0)
	e := newTestController(t)
	const gone, kept = int64(8), int64(9)
	e.repo.EXPECT().ListPausedAutomations(gomock.Any(), testUserID, maxPausedTasks).Return(base.PausedAutomations{
		Triggers: []model.EventTrigger{{ID: 1, Title: "t", EventID: 3, WorkspaceID: 4, UpdatedAt: now, MadeForUserID: gone, ChangedForUserID: kept}},
		Steps:    []model.WorkflowStep{{ID: 2, Title: "s", EventID: 3, WorkflowID: 5, WorkspaceID: 4, UpdatedAt: now, MadeForUserID: gone, ChangedForUserID: gone}},
	}, nil)
	e.repo.EXPECT().CountPausedAutomations(gomock.Any(), testUserID).Return(int64(700), nil)
	e.repo.EXPECT().ListAgentAutomations(gomock.Any(), testUserID, maxPausedTasks).Return(base.PausedAutomations{
		Triggers: []model.EventTrigger{{ID: 6, Title: "a", EventID: 3, WorkspaceID: 4}},
	}, nil)
	e.repo.EXPECT().ListAgentSchedules(gomock.Any(), testUserID, maxPausedTasks).Return([]model.Task{{ID: 7, Title: "nightly", WorkspaceID: 4, CronSchedule: "0 9 * * *"}}, nil)
	e.repo.EXPECT().ListEventsByUser(gomock.Any(), testUserID).Return([]model.Event{{ID: 3, Name: "built"}}, nil)
	e.repo.EXPECT().SystemListUsers(gomock.Any(), []int64{gone, kept, gone, gone, 0, 0}).Return([]model.User{{ID: kept, Name: "K", Email: "k@example.com"}}, nil)
	e.repo.EXPECT().ListWorkflowsByUser(gomock.Any(), testUserID).Return([]model.Workflow{{ID: 5, Name: "release"}}, nil)
	e.repo.EXPECT().ListLeavers(gomock.Any(), testUserID).Return([]int64{0, gone}, nil)
	e.repo.EXPECT().ListHookRegistrations(gomock.Any(), testUserID).Return([]model.HookRegistration{{ID: 8, Name: "ci", Enabled: true}}, nil)
	e.repo.EXPECT().ListAccountSlackChannels(gomock.Any(), testUserID).Return([]model.SlackChannelLink{
		{SlackWorkspaceLink: model.SlackWorkspaceLink{WorkspaceID: 4, SlackChannelID: "C1", SlackChannelName: "ops"}},
		{SlackWorkspaceLink: model.SlackWorkspaceLink{WorkspaceID: 5, SlackChannelID: "C2"}},
	}, nil)

	rs, err := e.controller.ListPausedWork(t.Context(), entity.ListPausedWorkRequest{UserID: testUserIDStr, Shared: true})
	if err != nil {
		t.Fatal(err)
	}
	goneP, keptP, nobody := entity.PausedTaskPerson{ID: gone}, entity.PausedTaskPerson{ID: kept, Name: "K", Email: "k@example.com"}, entity.PausedTaskPerson{}
	if want := []entity.Automation{
		{ID: 1, Kind: entity.AutomationTrigger, Title: "t", WorkspaceID: 4, EventID: 3, EventName: "built", PausedAt: now, MadeBy: goneP, ChangedBy: keptP},
		{ID: 2, Kind: entity.AutomationStep, Title: "s", WorkspaceID: 4, EventID: 3, EventName: "built", WorkflowID: 5, WorkflowName: "release", PausedAt: now, MadeBy: goneP, ChangedBy: goneP},
	}; !reflect.DeepEqual(rs.Paused, want) {
		t.Errorf("paused %+v", rs.Paused)
	}
	if rs.Total != 700 {
		t.Errorf("total %d", rs.Total)
	}
	// What an agent made runs: it has no time it was paused at.
	if got := rs.AgentMade; len(got) != 2 || got[0].ID != 6 || got[0].MadeBy != nobody ||
		got[1] != (entity.Automation{ID: 7, Kind: entity.AutomationSchedule, Title: "nightly", WorkspaceID: 4, CronSchedule: "0 9 * * *"}) {
		t.Errorf("made by an agent %+v", got)
	}
	if !slices.Equal(rs.Hooks, []entity.HookAddress{{ID: 8, Name: "ci", Enabled: true}}) ||
		!slices.Equal(rs.SlackChannels, []entity.SlackChannel{{WorkspaceID: 4, Name: "ops"}, {WorkspaceID: 5, Name: "C2"}}) {
		t.Errorf("may reach %+v %+v", rs.Hooks, rs.SlackChannels)
	}
	// Somebody whose account is gone is not named.
	if !slices.Equal(rs.LeftUserIDs, []int64{gone}) {
		t.Errorf("who left %v", rs.LeftUserIDs)
	}
}

// Where nobody left, nothing is listed to look at again, and an empty list
// reads no names.
func TestListPausedWorkOfOnePerson(t *testing.T) {
	e := newTestController(t)
	e.repo.EXPECT().ListPausedAutomations(gomock.Any(), testUserID, maxPausedTasks).Return(base.PausedAutomations{}, nil)
	e.repo.EXPECT().CountPausedAutomations(gomock.Any(), testUserID).Return(int64(0), nil)
	e.repo.EXPECT().ListLeavers(gomock.Any(), testUserID).Return(nil, nil)
	rs, err := e.controller.ListPausedWork(t.Context(), entity.ListPausedWorkRequest{UserID: testUserIDStr})
	if err != nil || rs.Paused != nil || rs.AgentMade != nil || rs.Hooks != nil || rs.SlackChannels != nil {
		t.Errorf("listed %+v, %v", rs, err)
	}
}

func TestListPausedWorkFails(t *testing.T) {
	for failing := range 9 {
		e := newTestController(t)
		errs := [10]error{}
		errs[failing] = errors.New("boom")
		one := base.PausedAutomations{Steps: []model.WorkflowStep{{ID: 2}}}
		e.repo.EXPECT().ListPausedAutomations(gomock.Any(), gomock.Any(), gomock.Any()).Return(one, errs[0])
		e.repo.EXPECT().CountPausedAutomations(gomock.Any(), gomock.Any()).Return(int64(1), errs[9]).MaxTimes(1)
		e.repo.EXPECT().ListAgentAutomations(gomock.Any(), gomock.Any(), gomock.Any()).Return(one, errs[1]).MaxTimes(1)
		e.repo.EXPECT().ListAgentSchedules(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, errs[2]).MaxTimes(1)
		e.repo.EXPECT().ListEventsByUser(gomock.Any(), gomock.Any()).Return(nil, errs[3]).MaxTimes(1)
		e.repo.EXPECT().SystemListUsers(gomock.Any(), gomock.Any()).Return(nil, errs[4]).MaxTimes(1)
		e.repo.EXPECT().ListWorkflowsByUser(gomock.Any(), gomock.Any()).Return(nil, errs[5]).MaxTimes(1)
		e.repo.EXPECT().ListLeavers(gomock.Any(), gomock.Any()).Return([]int64{1}, errs[6]).MaxTimes(1)
		e.repo.EXPECT().ListHookRegistrations(gomock.Any(), gomock.Any()).Return(nil, errs[7]).MaxTimes(1)
		e.repo.EXPECT().ListAccountSlackChannels(gomock.Any(), gomock.Any()).Return(nil, errs[8]).MaxTimes(1)
		if _, err := e.controller.ListPausedWork(t.Context(), entity.ListPausedWorkRequest{UserID: testUserIDStr, Shared: true}); !errors.Is(err, errs[failing]) {
			t.Errorf("read %d failed: %v", failing, err)
		}
	}
}

func TestStartPausedWork(t *testing.T) {
	e := newTestController(t)
	boom := errors.New("boom")
	req := entity.StartPausedWorkRequest{UserID: testUserIDStr, PersonID: "7", TriggerIDs: []int64{1}, StepIDs: []int64{2}}
	e.repo.EXPECT().StartPausedAutomations(gomock.Any(), testUserID, int64(7), []int64{1}, []int64{2}, false, gomock.Any()).Return([]int64{1}, []int64{2}, nil)
	rs, err := e.controller.StartPausedWork(t.Context(), req)
	if err != nil || !slices.Equal(rs.TriggerIDs, []int64{1}) || !slices.Equal(rs.StepIDs, []int64{2}) {
		t.Errorf("started %+v, %v", rs, err)
	}
	e.repo.EXPECT().StartPausedAutomations(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), true, gomock.Any()).Return(nil, nil, boom)
	if _, err := e.controller.StartPausedWork(t.Context(), entity.StartPausedWorkRequest{UserID: testUserIDStr, All: true}); !errors.Is(err, boom) {
		t.Errorf("failed: %v", err)
	}
}

func TestCountPausedAutomations(t *testing.T) {
	e := newTestController(t)
	e.repo.EXPECT().CountPausedAutomations(gomock.Any(), int64(4)).Return(int64(2), nil)
	if n, err := e.controller.CountPausedAutomations(t.Context(), 4); n != 2 || err != nil {
		t.Errorf("counted %d, %v", n, err)
	}
}
