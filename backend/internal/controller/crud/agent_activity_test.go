// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func TestRecordSessionActivity(t *testing.T) {
	env := newTestController(t)
	sessions := []entity.SessionActivity{{SessionID: 9, UsageLimited: true}}
	env.repo.EXPECT().RecordSessionActivity(gomock.Any(), int64(3), []model.SessionActivity{{SessionID: 9, UsageLimited: true, Anew: true}}).
		Return(errors.New("database unavailable"))
	env.repo.EXPECT().SessionsOnMachine(gomock.Any(), int64(3), []int64{9}).Return(nil, nil)

	_, err := env.controller.RecordSessionActivity(t.Context(), entity.RecordSessionActivityRequest{MachineID: 3, Sessions: sessions})
	if err == nil || err.Error() != "database unavailable" {
		t.Errorf("err = %v", err)
	}
}

// Each workspace once, from its newest session, with its latest ongoing task,
// and a workspace with a task and no session listed too.
func TestListAgentActivity(t *testing.T) {
	env := newTestController(t)
	uid := monoflake.IDFromBase62(testUserBase62).Int64()
	seen := time.Now()

	env.repo.EXPECT().ListLiveSessionsByUser(gomock.Any(), uid).Return([]model.Session{
		{ID: 10, MachineID: 3, WorkspaceID: 7, Model: "opus", LastOutputAt: &seen, UsageLimited: true},
		{ID: 9, MachineID: 4, WorkspaceID: 7, Model: "sonnet"},
	}, nil)
	env.repo.EXPECT().LatestOngoingAgentTasks(gomock.Any(), uid).Return(map[int64]int64{7: 70, 8: 80}, nil)
	env.repo.EXPECT().WorkspaceNamesByID(gomock.Any(), []int64{7}, uid).Return(map[int64]string{7: "api"}, nil)

	rs, err := env.controller.ListAgentActivity(t.Context(), entity.ListAgentActivityRequest{UserID: testUserBase62})
	if err != nil {
		t.Fatal(err)
	}
	want := map[int64]entity.AgentActivity{
		7: {WorkspaceID: 7, WorkspaceName: "api", MachineID: 3, Model: "opus", LastOutputAt: &seen, UsageLimited: true, TaskID: 70},
		8: {WorkspaceID: 8, TaskID: 80},
	}
	if len(rs.Workspaces) != len(want) {
		t.Fatalf("workspaces = %+v", rs.Workspaces)
	}
	for id, w := range want {
		if got := rs.Workspaces[id]; got != w {
			t.Errorf("workspace %d = %+v, want %+v", id, got, w)
		}
	}
}

// The names are best effort: a failed lookup still answers.
func TestListAgentActivity_NamesAreBestEffort(t *testing.T) {
	env := newTestController(t)
	uid := monoflake.IDFromBase62(testUserBase62).Int64()
	env.repo.EXPECT().ListLiveSessionsByUser(gomock.Any(), uid).Return([]model.Session{{ID: 9, MachineID: 3, WorkspaceID: 7}}, nil)
	env.repo.EXPECT().LatestOngoingAgentTasks(gomock.Any(), uid).Return(nil, nil)
	env.repo.EXPECT().WorkspaceNamesByID(gomock.Any(), []int64{7}, uid).Return(nil, errors.New("database unavailable"))

	rs, err := env.controller.ListAgentActivity(t.Context(), entity.ListAgentActivityRequest{UserID: testUserBase62})
	if err != nil {
		t.Fatal(err)
	}
	if got := rs.Workspaces[7]; got.MachineID != 3 || got.WorkspaceName != "" {
		t.Errorf("workspace 7 = %+v", got)
	}
}

func TestListAgentActivity_Fails(t *testing.T) {
	uid := monoflake.IDFromBase62(testUserBase62).Int64()
	t.Run("no user", func(t *testing.T) {
		env := newTestController(t)
		if _, err := env.controller.ListAgentActivity(t.Context(), entity.ListAgentActivityRequest{}); err == nil {
			t.Error("no error")
		}
	})
	t.Run("sessions", func(t *testing.T) {
		env := newTestController(t)
		env.repo.EXPECT().ListLiveSessionsByUser(gomock.Any(), uid).Return(nil, errors.New("database unavailable"))
		if _, err := env.controller.ListAgentActivity(t.Context(), entity.ListAgentActivityRequest{UserID: testUserBase62}); err == nil {
			t.Error("no error")
		}
	})
	t.Run("tasks", func(t *testing.T) {
		env := newTestController(t)
		env.repo.EXPECT().ListLiveSessionsByUser(gomock.Any(), uid).Return(nil, nil)
		env.repo.EXPECT().LatestOngoingAgentTasks(gomock.Any(), uid).Return(nil, errors.New("database unavailable"))
		if _, err := env.controller.ListAgentActivity(t.Context(), entity.ListAgentActivityRequest{UserID: testUserBase62}); err == nil {
			t.Error("no error")
		}
	})
}

// askingSessions are the live sessions of three workspaces: the agent of 7 has
// a question waiting in its terminal, 8's has none, and 9 has no agent.
var askingSessions = []model.Session{
	{ID: 10, MachineID: 3, WorkspaceID: 7, Asking: true},
	{ID: 11, MachineID: 3, WorkspaceID: 8},
}

// askingByName is whether each workspace's agent is said to be asking.
func askingByName(ws []entity.Workspace) map[string]bool {
	out := make(map[string]bool, len(ws))
	for _, w := range ws {
		out[w.Name] = w.AgentAsking
	}
	return out
}

// The list says which agents have a question waiting in their terminal, so a
// page loaded, or a stream reconnected, after the question came up still
// shows it: the live event that first said so is never sent again.
func TestListWorkspaces_SaysWhichAgentsAreAsking(t *testing.T) {
	env := newTestController(t)
	env.repo.EXPECT().HasArchivedWorkspaces(gomock.Any(), testUserID).Return(false, nil)
	env.repo.EXPECT().ListWorkspaces(gomock.Any(), testUserID, false).
		Return([]model.Workspace{{ID: 7, Name: "api"}, {ID: 8, Name: "web"}, {ID: 9, Name: "docs"}}, nil)
	env.repo.EXPECT().ListLiveSessionsByUser(gomock.Any(), testUserID).Return(askingSessions, nil)

	rs, err := env.controller.ListWorkspaces(t.Context(), entity.ListWorkspacesRequest{UserID: testUserIDStr})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := askingByName(rs.Workspaces), map[string]bool{"api": true, "web": false, "docs": false}; !reflect.DeepEqual(got, want) {
		t.Errorf("the list says the agents asking are %v, want %v", got, want)
	}
}

// A workspace's own read says it too: its page and its tasks' pages merge that
// read into the list every time they load.
func TestGetWorkspace_SaysWhetherItsAgentIsAsking(t *testing.T) {
	for _, tc := range []struct {
		name string
		id   int64
		want bool
	}{
		{"an agent with a question waiting", 7, true},
		{"an agent with none", 8, false},
		{"no agent", 9, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newTestController(t)
			env.repo.EXPECT().GetWorkspace(gomock.Any(), tc.id, testUserID).Return(model.Workspace{ID: tc.id, UserID: testUserID, Name: "api"}, nil)
			env.repo.EXPECT().ListLiveSessionsByUser(gomock.Any(), testUserID).Return(askingSessions, nil)

			rs, err := env.controller.GetWorkspace(t.Context(), entity.GetWorkspaceRequest{ID: tc.id, UserID: testUserIDStr})
			if err != nil {
				t.Fatal(err)
			}
			if rs.Workspace.AgentAsking != tc.want {
				t.Errorf("workspace %d read with agentAsking %v, want %v", tc.id, rs.Workspace.AgentAsking, tc.want)
			}
		})
	}
}

// Whether an agent asks only adds to a read: a failed lookup answers the
// workspaces with nobody asking, rather than no workspaces at all.
func TestWorkspaceReads_AskingIsBestEffort(t *testing.T) {
	t.Run("list", func(t *testing.T) {
		env := newTestController(t)
		env.repo.EXPECT().HasArchivedWorkspaces(gomock.Any(), testUserID).Return(false, nil)
		env.repo.EXPECT().ListWorkspaces(gomock.Any(), testUserID, false).Return([]model.Workspace{{ID: 7, Name: "api"}}, nil)
		env.repo.EXPECT().ListLiveSessionsByUser(gomock.Any(), testUserID).Return(nil, errors.New("database unavailable"))
		rs, err := env.controller.ListWorkspaces(t.Context(), entity.ListWorkspacesRequest{UserID: testUserIDStr})
		if err != nil || len(rs.Workspaces) != 1 || rs.Workspaces[0].AgentAsking {
			t.Errorf("with the sessions unreadable the list answered %+v (%v), want api with nobody asking", rs, err)
		}
	})
	t.Run("get", func(t *testing.T) {
		env := newTestController(t)
		env.repo.EXPECT().GetWorkspace(gomock.Any(), int64(7), testUserID).Return(model.Workspace{ID: 7, Name: "api"}, nil)
		env.repo.EXPECT().ListLiveSessionsByUser(gomock.Any(), testUserID).Return(nil, errors.New("database unavailable"))
		rs, err := env.controller.GetWorkspace(t.Context(), entity.GetWorkspaceRequest{ID: 7, UserID: testUserIDStr})
		if err != nil || rs.Workspace.Name != "api" || rs.Workspace.AgentAsking {
			t.Errorf("with the sessions unreadable the read answered %+v (%v), want api with nobody asking", rs, err)
		}
	})
}

// An account with no workspaces has no agent to ask about, and no sessions are
// read for it.
func TestListWorkspaces_NoneReadsNoSessions(t *testing.T) {
	env := newTestController(t)
	env.repo.EXPECT().HasArchivedWorkspaces(gomock.Any(), testUserID).Return(false, nil)
	env.repo.EXPECT().ListWorkspaces(gomock.Any(), testUserID, false).Return(nil, nil)
	rs, err := env.controller.ListWorkspaces(t.Context(), entity.ListWorkspacesRequest{UserID: testUserIDStr})
	if err != nil || len(rs.Workspaces) != 0 {
		t.Errorf("an account with no workspaces listed %+v (%v), want none", rs, err)
	}
}
