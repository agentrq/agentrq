// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/taskagent"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// longAgo is when a server started that has been up for a day.
func upForADay(env *testEnv) { env.controller.(*controller).started = time.Now().Add(-24 * time.Hour) }

func ago(d time.Duration) *time.Time {
	at := time.Now().Add(-d)
	return &at
}

// theTask is workspace 7's one ongoing task, naming no agent.
var theTask = []model.Task{{ID: 1, WorkspaceID: 7}}

// expectTasks has the ongoing tasks of the workspaces read, then which of them
// have a request still to answer.
func expectTasks(env *testEnv, uid int64, workspaces []int64, tasks []model.Task, waiting []int64) {
	ids := make([]int64, len(tasks))
	for i, t := range tasks {
		ids[i] = t.ID
	}
	env.repo.EXPECT().ListOngoingAgentTasks(gomock.Any(), uid, workspaces).Return(tasks, nil)
	env.repo.EXPECT().TasksAwaitingAPerson(gomock.Any(), uid, ids).Return(waiting, nil)
}

// agentID is what a task naming the agent carries.
func agentID(name string) int64 { return taskagent.New(taskagent.Params{}).AgentID(name) }

// An agent is said not to answer only with a task, after ten quiet minutes, and
// never while it waits for a person.
func TestGetWorkspace_SaysWhenItsAgentDoesNotAnswer(t *testing.T) {
	quiet := model.Session{ID: 10, WorkspaceID: 7, Kind: "claude-code", QuietSince: ago(12 * time.Minute), HeardAt: ago(10 * time.Second)}
	short, asking, limited, asleep, unheard := quiet, quiet, quiet, quiet, quiet
	asleep.HeardAt = ago(3 * time.Minute)
	unheard.HeardAt = nil
	short.QuietSince = ago(9 * time.Minute)
	asking.Asking = true
	limited.UsageLimited = true
	down := errors.New("database unavailable")
	for name, tc := range map[string]struct {
		row      model.Session
		tasks    []model.Task
		waiting  []int64
		tasksErr error
		waitErr  error
		reads    int // of the tasks and of what waits
		want     bool
	}{
		"quiet with a task":          {row: quiet, tasks: theTask, reads: 2, want: true},
		"not yet ten minutes":        {row: short},
		"answering":                  {row: model.Session{ID: 10, WorkspaceID: 7}},
		"a question in its terminal": {row: asking},
		"a usage limit":              {row: limited},
		"not heard of for a while":   {row: asleep},
		"never heard of":             {row: unheard},
		"no task":                    {row: quiet, reads: 1},
		"a request to answer":        {row: quiet, tasks: theTask, waiting: []int64{1}, reads: 2},
		"the tasks unreadable":       {row: quiet, tasksErr: down, reads: 1},
		"the requests unreadable":    {row: quiet, tasks: theTask, waitErr: down, reads: 2},
	} {
		t.Run(name, func(t *testing.T) {
			env := newTestController(t)
			upForADay(env)
			env.repo.EXPECT().GetWorkspace(gomock.Any(), int64(7), testUserID).Return(model.Workspace{ID: 7}, nil)
			env.repo.EXPECT().ListLiveSessionsByUser(gomock.Any(), testUserID).Return([]model.Session{tc.row}, nil)
			if tc.reads > 0 {
				env.repo.EXPECT().ListOngoingAgentTasks(gomock.Any(), testUserID, []int64{7}).Return(tc.tasks, tc.tasksErr)
			}
			if tc.reads > 1 {
				env.repo.EXPECT().TasksAwaitingAPerson(gomock.Any(), testUserID, []int64{1}).Return(tc.waiting, tc.waitErr)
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

// With several agents, the quiet one is judged by its own tasks: those naming
// it. One naming none may be either's, so it makes no case for a warning, and
// a request waiting in it still holds one back.
func TestGetWorkspace_JudgesTheQuietAgentByItsOwnTasks(t *testing.T) {
	claude, codex := agentID("claude-code"), agentID("codex-acp")
	for name, tc := range map[string]struct {
		tasks   []model.Task
		waiting []int64
		want    []int64 // the tasks named, nil for no warning
	}{
		"only the other has a task": {tasks: []model.Task{{ID: 1, WorkspaceID: 7, AgentID: codex}}},
		"its own task": {
			tasks: []model.Task{{ID: 1, WorkspaceID: 7, AgentID: codex}, {ID: 2, WorkspaceID: 7, AgentID: claude}, {ID: 3, WorkspaceID: 8, AgentID: claude}},
			want:  []int64{2},
		},
		"the other waits for a person": {
			tasks:   []model.Task{{ID: 1, WorkspaceID: 7, AgentID: codex}, {ID: 2, WorkspaceID: 7, AgentID: claude}},
			waiting: []int64{1},
			want:    []int64{2},
		},
		"its own waits for a person": {tasks: []model.Task{{ID: 2, WorkspaceID: 7, AgentID: claude}}, waiting: []int64{2}},
		"a task naming none":         {tasks: theTask},
		"one naming none waits": {
			tasks:   []model.Task{{ID: 1, WorkspaceID: 7}, {ID: 2, WorkspaceID: 7, AgentID: claude}},
			waiting: []int64{1},
		},
	} {
		t.Run(name, func(t *testing.T) {
			env := newTestController(t)
			withTaskAgents(env)
			upForADay(env)
			env.repo.EXPECT().GetWorkspace(gomock.Any(), int64(7), testUserID).Return(model.Workspace{ID: 7}, nil)
			env.repo.EXPECT().ListLiveSessionsByUser(gomock.Any(), testUserID).Return([]model.Session{
				{ID: 10, WorkspaceID: 7, Kind: "claude-code", QuietSince: ago(time.Hour), HeardAt: ago(0)},
				{ID: 11, WorkspaceID: 7, Kind: "acp", Agent: "codex-acp", HeardAt: ago(0)},
			}, nil)
			expectTasks(env, testUserID, []int64{7}, tc.tasks, tc.waiting)
			rs, err := env.controller.GetWorkspace(t.Context(), entity.GetWorkspaceRequest{ID: 7, UserID: testUserIDStr})
			if err != nil {
				t.Fatal(err)
			}
			if got := rs.Workspace; (got.NoAnswerSince != nil) != (tc.want != nil) || !slices.Equal(got.NoAnswerTaskIDs, tc.want) {
				t.Errorf("since %v on %v, want tasks %v", got.NoAnswerSince, got.NoAnswerTaskIDs, tc.want)
			}
		})
	}
}

// Only Claude Code's screen can be read for this: another program's, quiet by
// the same rule, says nothing.
func TestGetWorkspace_SaysNoAnswerOnlyOfClaudeCode(t *testing.T) {
	env := newTestController(t)
	withTaskAgents(env)
	upForADay(env)
	env.repo.EXPECT().GetWorkspace(gomock.Any(), int64(7), testUserID).Return(model.Workspace{ID: 7}, nil)
	env.repo.EXPECT().ListLiveSessionsByUser(gomock.Any(), testUserID).Return([]model.Session{
		{ID: 11, WorkspaceID: 7, Kind: "acp-gateway", Agent: "codex-acp", QuietSince: ago(time.Hour), HeardAt: ago(0)},
	}, nil)
	rs, err := env.controller.GetWorkspace(t.Context(), entity.GetWorkspaceRequest{ID: 7, UserID: testUserIDStr})
	if err != nil || rs.Workspace.NoAnswerSince != nil {
		t.Errorf("says %v, %v", rs.Workspace.NoAnswerSince, err)
	}
}

// A server just started heard nothing before: its clock begins with it.
func TestNoAnswerIsCountedFromTheServersStart(t *testing.T) {
	env := newTestController(t)
	env.repo.EXPECT().HasArchivedWorkspaces(gomock.Any(), testUserID).Return(false, nil)
	env.repo.EXPECT().ListWorkspaces(gomock.Any(), testUserID, false).Return([]model.Workspace{{ID: 7}}, nil)
	env.repo.EXPECT().ListLiveSessionsByUser(gomock.Any(), testUserID).Return([]model.Session{{ID: 10, WorkspaceID: 7, Kind: "claude-code", QuietSince: ago(time.Hour), HeardAt: ago(0)}}, nil)
	rs, err := env.controller.ListWorkspaces(t.Context(), entity.ListWorkspacesRequest{UserID: testUserIDStr})
	if err != nil || rs.Workspaces[0].NoAnswerSince != nil {
		t.Errorf("a fresh server says %+v, %v", rs, err)
	}
}

// A workspace may run several agents: the longest quiet one is named.
func TestGetWorkspace_NamesTheLongestQuietAgent(t *testing.T) {
	env := newTestController(t)
	withTaskAgents(env)
	upForADay(env)
	env.repo.EXPECT().GetWorkspace(gomock.Any(), int64(7), testUserID).Return(model.Workspace{ID: 7}, nil)
	env.repo.EXPECT().ListLiveSessionsByUser(gomock.Any(), testUserID).Return([]model.Session{
		{ID: 12, WorkspaceID: 7, Kind: "claude-code", QuietSince: ago(15 * time.Minute), HeardAt: ago(0)},
		{ID: 11, WorkspaceID: 7, Kind: "claude-code", QuietSince: ago(40 * time.Minute), HeardAt: ago(0)},
		{ID: 10, WorkspaceID: 7, Kind: "claude-code", QuietSince: ago(20 * time.Minute), HeardAt: ago(0)},
	}, nil)
	expectTasks(env, testUserID, []int64{7}, []model.Task{{ID: 1, WorkspaceID: 7, AgentID: agentID("claude-code")}}, nil)
	rs, err := env.controller.GetWorkspace(t.Context(), entity.GetWorkspaceRequest{ID: 7, UserID: testUserIDStr})
	if err != nil || rs.Workspace.NoAnswerSessionID != 11 {
		t.Errorf("named session %d, %v", rs.Workspace.NoAnswerSessionID, err)
	}
}

// The supervisor reads the same beside the state, from the quiet agent's own
// session and task though another's is newer.
func TestListAgentActivity_SaysWhenAnAgentDoesNotAnswer(t *testing.T) {
	env := newTestController(t)
	withTaskAgents(env)
	upForADay(env)
	uid := monoflake.IDFromBase62(testUserBase62).Int64()
	since := ago(time.Hour)
	env.repo.EXPECT().ListLiveSessionsByUser(gomock.Any(), uid).Return([]model.Session{
		{ID: 11, MachineID: 4, WorkspaceID: 7, Kind: "acp", Agent: "codex-acp", HeardAt: ago(0)},
		{ID: 10, MachineID: 3, WorkspaceID: 7, Kind: "claude-code", QuietSince: since, HeardAt: ago(0)},
	}, nil)
	env.repo.EXPECT().LatestOngoingAgentTasks(gomock.Any(), uid).Return(map[int64]int64{7: 71}, nil)
	expectTasks(env, uid, []int64{7}, []model.Task{{ID: 70, WorkspaceID: 7, AgentID: agentID("claude-code")}, {ID: 71, WorkspaceID: 7, AgentID: agentID("codex-acp")}}, nil)
	env.repo.EXPECT().WorkspaceNamesByID(gomock.Any(), []int64{7}, uid).Return(nil, nil)
	rs, err := env.controller.ListAgentActivity(t.Context(), entity.ListAgentActivityRequest{UserID: testUserBase62})
	if err != nil {
		t.Fatal(err)
	}
	if got := rs.Workspaces[7]; got.NoAnswerSince == nil || !got.NoAnswerSince.Equal(*since) || got.MachineID != 3 || got.TaskID != 70 {
		t.Errorf("= %+v", got)
	}
}

// A heartbeat names the workspaces whose pages are to be told: those that do
// not answer, and those that did not until now.
func TestRecordSessionActivity_NamesWhoToTell(t *testing.T) {
	env := newTestController(t)
	withTaskAgents(env)
	upForADay(env)
	now := time.Now()
	rows := []model.Session{
		{ID: 1, UserID: testUserID, WorkspaceID: 7, Kind: "claude-code", QuietSince: ago(11 * time.Minute)}, // still quiet
		{ID: 2, UserID: testUserID, WorkspaceID: 8, Kind: "claude-code", QuietSince: ago(20 * time.Minute)}, // answers again
		{ID: 3, UserID: testUserID, WorkspaceID: 9},                                                         // quiet from now
		{ID: 4, UserID: testUserID, WorkspaceID: 6, Kind: "claude-code", QuietSince: ago(20 * time.Minute)}, // now at its limit
		{ID: 5, UserID: testUserID, WorkspaceID: 5, Kind: "claude-code", QuietSince: ago(20 * time.Minute)}, // answers, another does not
	}
	said := []entity.SessionActivity{{SessionID: 1, Quiet: true, At: now}, {SessionID: 2, At: now},
		{SessionID: 3, Quiet: true, At: now}, {SessionID: 4, Quiet: true, UsageLimited: true, At: now}, {SessionID: 5, At: now}}
	ids := []int64{1, 2, 3, 4, 5}
	env.repo.EXPECT().SessionsOnMachine(gomock.Any(), int64(11), ids).Return(rows, nil)
	env.repo.EXPECT().RecordSessionActivity(gomock.Any(), int64(11), gomock.Len(5)).Return(nil)
	// As the write left them, with the agent on another machine that keeps
	// workspace 5 waiting.
	env.repo.EXPECT().ListLiveSessionsByUser(gomock.Any(), testUserID).Return([]model.Session{
		{ID: 1, WorkspaceID: 7, Kind: "claude-code", QuietSince: rows[0].QuietSince, HeardAt: &now},
		{ID: 2, WorkspaceID: 8},
		{ID: 3, WorkspaceID: 9, Kind: "claude-code", QuietSince: &now, HeardAt: &now},
		{ID: 4, WorkspaceID: 6, Kind: "claude-code", QuietSince: rows[3].QuietSince, HeardAt: &now, UsageLimited: true},
		{ID: 5, WorkspaceID: 5},
		{ID: 6, WorkspaceID: 5, Kind: "claude-code", QuietSince: ago(30 * time.Minute), HeardAt: &now},
	}, nil)
	expectTasks(env, testUserID, []int64{7, 5}, []model.Task{{ID: 1, WorkspaceID: 7}, {ID: 5, WorkspaceID: 5, AgentID: agentID("claude-code")}}, nil)

	rs, err := env.controller.RecordSessionActivity(t.Context(), entity.RecordSessionActivityRequest{MachineID: 11, Sessions: said})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, n := range rs.NoAnswer {
		got[n.WorkspaceID] = n.Since != nil
	}
	ws := func(id int64) string { return monoflake.ID(id).String() }
	if i := slices.IndexFunc(rs.NoAnswer, func(n entity.NoAnswer) bool { return n.WorkspaceID == ws(7) }); i < 0 || rs.NoAnswer[i].SessionID != ws(1) || !slices.Equal(rs.NoAnswer[i].TaskIDs, []string{ws(1)}) {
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
	env.repo.EXPECT().SessionsOnMachine(gomock.Any(), int64(11), []int64{1}).Return([]model.Session{{ID: 1, UserID: testUserID, WorkspaceID: 7, Kind: "claude-code", QuietSince: ago(20 * time.Minute)}}, nil)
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
	env.repo.EXPECT().SessionsOnMachine(gomock.Any(), int64(11), []int64{1}).Return([]model.Session{{ID: 1, UserID: testUserID, WorkspaceID: 7, Kind: "claude-code", QuietSince: ago(time.Minute)}}, nil)
	env.repo.EXPECT().RecordSessionActivity(gomock.Any(), int64(11), gomock.Len(1)).Return(nil)
	rs, err := env.controller.RecordSessionActivity(t.Context(), entity.RecordSessionActivityRequest{MachineID: 11, Sessions: []entity.SessionActivity{{SessionID: 1, Quiet: true, At: time.Now()}}})
	if err != nil || len(rs.NoAnswer) != 0 {
		t.Errorf("= %+v, %v", rs, err)
	}
}

// Time nobody looked is not counted as silence: a quiet turn heard again after
// a sleep, or for the first time, is counted from now.
func TestRecordSessionActivity_CountsAnewAfterAGap(t *testing.T) {
	env := newTestController(t)
	now := time.Now()
	rows := []model.Session{
		{ID: 1, UserID: testUserID, WorkspaceID: 7, HeardAt: ago(15 * time.Second)},
		{ID: 2, UserID: testUserID, WorkspaceID: 7, HeardAt: ago(8 * time.Hour)},
		{ID: 3, UserID: testUserID, WorkspaceID: 7},
	}
	env.repo.EXPECT().SessionsOnMachine(gomock.Any(), int64(11), []int64{1, 2, 3}).Return(rows, nil)
	anew := map[int64]bool{}
	env.repo.EXPECT().RecordSessionActivity(gomock.Any(), int64(11), gomock.Any()).DoAndReturn(
		func(_ context.Context, _ int64, said []model.SessionActivity) error {
			for _, s := range said {
				anew[s.SessionID] = s.Anew
			}
			return nil
		})
	said := []entity.SessionActivity{{SessionID: 1, Quiet: true, At: now}, {SessionID: 2, Quiet: true, At: now}, {SessionID: 3, Quiet: true, At: now}}
	if _, err := env.controller.RecordSessionActivity(t.Context(), entity.RecordSessionActivityRequest{MachineID: 11, Sessions: said}); err != nil {
		t.Fatal(err)
	}
	if anew[1] || !anew[2] || !anew[3] || said[1].Anew {
		t.Errorf("anew = %v", anew)
	}
}
