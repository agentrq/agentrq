// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// longAgo is when a server started that has been up for a day.
func upForADay(env *testEnv) { env.controller.(*controller).started = time.Now().Add(-24 * time.Hour) }

func ago(d time.Duration) *time.Time {
	at := time.Now().Add(-d)
	return &at
}

// An agent is said not to answer only with a task, after ten quiet minutes, and
// never while it waits for a person.
func TestGetWorkspace_SaysWhenItsAgentDoesNotAnswer(t *testing.T) {
	quiet := model.Session{ID: 10, WorkspaceID: 7, QuietSince: ago(12 * time.Minute)}
	short, asking, limited := quiet, quiet, quiet
	short.QuietSince = ago(9 * time.Minute)
	asking.Asking = true
	limited.UsageLimited = true
	down := errors.New("database unavailable")
	for name, tc := range map[string]struct {
		row      model.Session
		tasks    map[int64]int64
		waiting  []int64
		tasksErr error
		waitErr  error
		reads    int // of the tasks and of what waits
		want     bool
	}{
		"quiet with a task":          {row: quiet, tasks: map[int64]int64{7: 1}, reads: 2, want: true},
		"not yet ten minutes":        {row: short},
		"answering":                  {row: model.Session{ID: 10, WorkspaceID: 7}},
		"a question in its terminal": {row: asking},
		"a usage limit":              {row: limited},
		"no task":                    {row: quiet, tasks: map[int64]int64{}, reads: 2},
		"a request to answer":        {row: quiet, tasks: map[int64]int64{7: 1}, waiting: []int64{7}, reads: 2},
		"the tasks unreadable":       {row: quiet, tasksErr: down, reads: 1},
		"the requests unreadable":    {row: quiet, tasks: map[int64]int64{7: 1}, waitErr: down, reads: 2},
	} {
		t.Run(name, func(t *testing.T) {
			env := newTestController(t)
			upForADay(env)
			env.repo.EXPECT().GetWorkspace(gomock.Any(), int64(7), testUserID).Return(model.Workspace{ID: 7}, nil)
			env.repo.EXPECT().ListLiveSessionsByUser(gomock.Any(), testUserID).Return([]model.Session{tc.row}, nil)
			if tc.reads > 0 {
				env.repo.EXPECT().LatestOngoingAgentTasks(gomock.Any(), testUserID).Return(tc.tasks, tc.tasksErr)
			}
			if tc.reads > 1 {
				env.repo.EXPECT().WorkspacesAwaitingAPerson(gomock.Any(), testUserID, []int64{7}).Return(tc.waiting, tc.waitErr)
			}
			rs, err := env.controller.GetWorkspace(t.Context(), entity.GetWorkspaceRequest{ID: 7, UserID: testUserIDStr})
			if err != nil {
				t.Fatal(err)
			}
			got := rs.Workspace.NoAnswerSince
			if (got != nil) != tc.want || tc.want && !got.Equal(*tc.row.QuietSince) {
				t.Errorf("since %v, want one: %v", got, tc.want)
			}
		})
	}
}

// A server just started heard nothing before: its clock begins with it.
func TestNoAnswerIsCountedFromTheServersStart(t *testing.T) {
	env := newTestController(t)
	env.repo.EXPECT().ListWorkspaces(gomock.Any(), testUserID, false).Return([]model.Workspace{{ID: 7}}, nil)
	env.repo.EXPECT().ListLiveSessionsByUser(gomock.Any(), testUserID).Return([]model.Session{{ID: 10, WorkspaceID: 7, QuietSince: ago(time.Hour)}}, nil)
	rs, err := env.controller.ListWorkspaces(t.Context(), entity.ListWorkspacesRequest{UserID: testUserIDStr})
	if err != nil || rs.Workspaces[0].NoAnswerSince != nil {
		t.Errorf("a fresh server says %+v, %v", rs, err)
	}
}

// A workspace may run several agents: the longest quiet one is named.
func TestGetWorkspace_NamesTheLongestQuietAgent(t *testing.T) {
	env := newTestController(t)
	upForADay(env)
	env.repo.EXPECT().GetWorkspace(gomock.Any(), int64(7), testUserID).Return(model.Workspace{ID: 7}, nil)
	env.repo.EXPECT().ListLiveSessionsByUser(gomock.Any(), testUserID).Return([]model.Session{
		{ID: 12, WorkspaceID: 7, QuietSince: ago(15 * time.Minute)},
		{ID: 11, WorkspaceID: 7, QuietSince: ago(40 * time.Minute)},
		{ID: 10, WorkspaceID: 7, QuietSince: ago(20 * time.Minute)},
	}, nil)
	env.repo.EXPECT().LatestOngoingAgentTasks(gomock.Any(), testUserID).Return(map[int64]int64{7: 1}, nil)
	env.repo.EXPECT().WorkspacesAwaitingAPerson(gomock.Any(), testUserID, []int64{7}).Return(nil, nil)
	rs, err := env.controller.GetWorkspace(t.Context(), entity.GetWorkspaceRequest{ID: 7, UserID: testUserIDStr})
	if err != nil || rs.Workspace.NoAnswerSessionID != 11 {
		t.Errorf("named session %d, %v", rs.Workspace.NoAnswerSessionID, err)
	}
}

// The supervisor reads the same beside the state.
func TestListAgentActivity_SaysWhenAnAgentDoesNotAnswer(t *testing.T) {
	env := newTestController(t)
	upForADay(env)
	uid := monoflake.IDFromBase62(testUserBase62).Int64()
	since := ago(time.Hour)
	env.repo.EXPECT().ListLiveSessionsByUser(gomock.Any(), uid).Return([]model.Session{{ID: 10, MachineID: 3, WorkspaceID: 7, QuietSince: since}}, nil)
	env.repo.EXPECT().LatestOngoingAgentTasks(gomock.Any(), uid).Return(map[int64]int64{7: 70}, nil).Times(2)
	env.repo.EXPECT().WorkspacesAwaitingAPerson(gomock.Any(), uid, []int64{7}).Return(nil, nil)
	env.repo.EXPECT().WorkspaceNamesByID(gomock.Any(), []int64{7}, uid).Return(nil, nil)
	rs, err := env.controller.ListAgentActivity(t.Context(), entity.ListAgentActivityRequest{UserID: testUserBase62})
	if err != nil {
		t.Fatal(err)
	}
	if got := rs.Workspaces[7].NoAnswerSince; got == nil || !got.Equal(*since) {
		t.Errorf("since %v", got)
	}
}

// A heartbeat names the workspaces whose pages are to be told: those that do
// not answer, and those that did not until now.
func TestRecordSessionActivity_NamesWhoToTell(t *testing.T) {
	env := newTestController(t)
	upForADay(env)
	now := time.Now()
	rows := []model.Session{
		{ID: 1, UserID: testUserID, WorkspaceID: 7, QuietSince: ago(11 * time.Minute)}, // still quiet
		{ID: 2, UserID: testUserID, WorkspaceID: 8, QuietSince: ago(20 * time.Minute)}, // answers again
		{ID: 3, UserID: testUserID, WorkspaceID: 9},                                    // quiet from now
		{ID: 4, UserID: testUserID, WorkspaceID: 6, QuietSince: ago(20 * time.Minute)}, // now at its limit
		{ID: 5, UserID: testUserID, WorkspaceID: 5, QuietSince: ago(20 * time.Minute)}, // answers, another does not
	}
	said := []entity.SessionActivity{{SessionID: 1, Quiet: true, At: now}, {SessionID: 2, At: now},
		{SessionID: 3, Quiet: true, At: now}, {SessionID: 4, Quiet: true, UsageLimited: true, At: now}, {SessionID: 5, At: now}}
	ids := []int64{1, 2, 3, 4, 5}
	env.repo.EXPECT().SessionsOnMachine(gomock.Any(), int64(11), ids).Return(rows, nil)
	env.repo.EXPECT().RecordSessionActivity(gomock.Any(), int64(11), gomock.Len(5)).Return(nil)
	// As the write left them, with the agent on another machine that keeps
	// workspace 5 waiting.
	env.repo.EXPECT().ListLiveSessionsByUser(gomock.Any(), testUserID).Return([]model.Session{
		{ID: 1, WorkspaceID: 7, QuietSince: rows[0].QuietSince},
		{ID: 2, WorkspaceID: 8},
		{ID: 3, WorkspaceID: 9, QuietSince: &now},
		{ID: 4, WorkspaceID: 6, QuietSince: rows[3].QuietSince, UsageLimited: true},
		{ID: 5, WorkspaceID: 5},
		{ID: 6, WorkspaceID: 5, QuietSince: ago(30 * time.Minute)},
	}, nil)
	env.repo.EXPECT().LatestOngoingAgentTasks(gomock.Any(), testUserID).Return(map[int64]int64{7: 1, 8: 2, 9: 3, 6: 4, 5: 5}, nil)
	env.repo.EXPECT().WorkspacesAwaitingAPerson(gomock.Any(), testUserID, []int64{7, 5}).Return(nil, nil)

	rs, err := env.controller.RecordSessionActivity(t.Context(), entity.RecordSessionActivityRequest{MachineID: 11, Sessions: said})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, n := range rs.NoAnswer {
		got[n.WorkspaceID] = n.Since != nil
	}
	ws := func(id int64) string { return monoflake.ID(id).String() }
	if i := slices.IndexFunc(rs.NoAnswer, func(n entity.NoAnswer) bool { return n.WorkspaceID == ws(7) }); i < 0 || rs.NoAnswer[i].SessionID != ws(1) {
		t.Errorf("named %+v, not the quiet session", rs.NoAnswer)
	}
	if len(got) != 4 || !got[ws(5)] || !got[ws(7)] || got[ws(8)] || got[ws(6)] || !slices.ContainsFunc(rs.NoAnswer, func(n entity.NoAnswer) bool { return n.WorkspaceID == ws(8) }) {
		t.Errorf("told %v", got)
	}
}

// Rows that cannot be read leave the heartbeat recorded and nobody told.
func TestRecordSessionActivity_RecordsWhatItCannotTell(t *testing.T) {
	env := newTestController(t)
	env.repo.EXPECT().SessionsOnMachine(gomock.Any(), int64(11), []int64{1}).Return(nil, errors.New("database unavailable"))
	env.repo.EXPECT().RecordSessionActivity(gomock.Any(), int64(11), gomock.Len(1)).Return(nil)
	rs, err := env.controller.RecordSessionActivity(t.Context(), entity.RecordSessionActivityRequest{MachineID: 11, Sessions: []entity.SessionActivity{{SessionID: 1}}})
	if err != nil || len(rs.NoAnswer) != 0 {
		t.Errorf("= %+v, %v", rs, err)
	}
}

// Nor is anybody told when the other agents cannot be read.
func TestRecordSessionActivity_TellsNobodyWithoutTheOthers(t *testing.T) {
	env := newTestController(t)
	env.repo.EXPECT().SessionsOnMachine(gomock.Any(), int64(11), []int64{1}).Return([]model.Session{{ID: 1, UserID: testUserID, WorkspaceID: 7, QuietSince: ago(20 * time.Minute)}}, nil)
	env.repo.EXPECT().RecordSessionActivity(gomock.Any(), int64(11), gomock.Len(1)).Return(nil)
	env.repo.EXPECT().ListLiveSessionsByUser(gomock.Any(), testUserID).Return(nil, errors.New("database unavailable"))
	rs, err := env.controller.RecordSessionActivity(t.Context(), entity.RecordSessionActivityRequest{MachineID: 11, Sessions: []entity.SessionActivity{{SessionID: 1}}})
	if err != nil || len(rs.NoAnswer) != 0 {
		t.Errorf("= %+v, %v", rs, err)
	}
}

// A heartbeat with no agent quiet for long reads nothing more.
func TestRecordSessionActivity_AsksNothingMoreWhileAllAnswer(t *testing.T) {
	env := newTestController(t)
	env.repo.EXPECT().SessionsOnMachine(gomock.Any(), int64(11), []int64{1}).Return([]model.Session{{ID: 1, UserID: testUserID, WorkspaceID: 7, QuietSince: ago(time.Minute)}}, nil)
	env.repo.EXPECT().RecordSessionActivity(gomock.Any(), int64(11), gomock.Len(1)).Return(nil)
	rs, err := env.controller.RecordSessionActivity(t.Context(), entity.RecordSessionActivityRequest{MachineID: 11, Sessions: []entity.SessionActivity{{SessionID: 1, Quiet: true, At: time.Now()}}})
	if err != nil || len(rs.NoAnswer) != 0 {
		t.Errorf("= %+v, %v", rs, err)
	}
}
