// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func ids(sessions []entity.SessionView) []int64 {
	var out []int64
	for _, s := range sessions {
		out = append(out, monoflake.IDFromBase62(s.ID).Int64())
	}
	return out
}

// Of the agents whose token the server refuses, those the machine runs are
// named to be stopped, and those it no longer runs to be started: but for one
// somebody asked to stop, and one never known to have run. One that was away
// only counts at the report after it is taken back, as any running one.
func TestReconcileSessionsNamesTheAgentsToStartAgain(t *testing.T) {
	env := newMachineTelemetryEnv(t)
	named := []int64{1, 2, 5, 6, 10}
	kept := time.Now()
	env.repo.EXPECT().StaleSessions(gomock.Any(), int64(11), int64(77), "new", gomock.Any()).Return([]model.Session{
		{ID: 1, Status: "running"}, {ID: 2, Status: "running", StopAsked: true}, {ID: 3, MachineID: 11, Status: "running"},
		{ID: 4, Status: "running", StopAsked: true}, {ID: 7, Status: "starting"}, {ID: 9, Status: "away", RestartAt: &kept},
		{ID: 10, MachineID: 11, Status: "starting"},
	}, nil)
	// Kept before the rows of those that ended are deleted, and one the
	// machine names counted as running, so that its end starts it again.
	gomock.InOrder(
		env.repo.EXPECT().KeepSessionForRestart(gomock.Any(), int64(3), int64(11), nil, gomock.Any(), false).Return(nil),
		env.repo.EXPECT().UpdateSessionState(gomock.Any(), int64(10), int64(11), "running", nil, nil, false).Return(nil),
		env.repo.EXPECT().ReconcileSessions(gomock.Any(), int64(11), named, gomock.Any()).Return(nil),
	)
	env.repo.EXPECT().SessionsOnMachine(gomock.Any(), int64(11), named).Return([]model.Session{
		{ID: 1, Status: "running"}, {ID: 2, Status: "running"},
		{ID: 5, UserID: 77, WorkspaceID: 105, Status: "away", TokenKey: "former"}, {ID: 6, UserID: 77, WorkspaceID: 106, Status: "away", TokenKey: "new"},
		{ID: 10, Status: "running"},
	}, nil)
	env.repo.EXPECT().GetWorkspace(gomock.Any(), gomock.Any(), int64(77)).Return(model.Workspace{}, nil).Times(2)
	env.repo.EXPECT().ActiveSessionsForWorkspace(gomock.Any(), gomock.Any(), int64(77)).Return(nil, nil).Times(2)
	env.repo.EXPECT().ResumeSession(gomock.Any(), gomock.Any(), int64(11)).Return(true, nil).Times(2)

	req := entity.ReconcileSessionsRequest{MachineID: 11, UserID: 77, Running: named, TokenKey: "new"}
	res, err := env.controller.ReconcileSessions(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(res.Stale); !reflect.DeepEqual(got, []int64{1, 2, 10}) {
		t.Errorf("to stop: %v", got)
	}
	if got := ids(res.Ended); !reflect.DeepEqual(got, []int64{3, 9}) {
		t.Errorf("to start: %v", got)
	}

	req.Running = nil
	env.repo.EXPECT().StaleSessions(gomock.Any(), int64(11), int64(77), "new", gomock.Any()).Return(nil, errors.New("no database"))
	if _, err := env.controller.ReconcileSessions(t.Context(), req); err == nil {
		t.Error("it went on without them")
	}
	env.repo.EXPECT().StaleSessions(gomock.Any(), int64(11), int64(77), "new", gomock.Any()).Return([]model.Session{{ID: 3, Status: "running"}}, nil)
	env.repo.EXPECT().KeepSessionForRestart(gomock.Any(), int64(3), gomock.Any(), nil, gomock.Any(), false).Return(errors.New("no database"))
	if _, err := env.controller.ReconcileSessions(t.Context(), req); err == nil {
		t.Error("it deleted a session it could not keep")
	}
	req.Running = []int64{3}
	env.repo.EXPECT().StaleSessions(gomock.Any(), int64(11), int64(77), "new", gomock.Any()).Return([]model.Session{{ID: 3, Status: "starting"}}, nil)
	env.repo.EXPECT().UpdateSessionState(gomock.Any(), int64(3), gomock.Any(), "running", nil, nil, false).Return(errors.New("no database"))
	if _, err := env.controller.ReconcileSessions(t.Context(), req); err == nil {
		t.Error("it stopped one whose end would not start it again")
	}
}

// An ended session whose agent starts again is kept until that is settled.
func TestUpdateSessionStateKeepsOneToStartAgain(t *testing.T) {
	env := newMachineTelemetryEnv(t)
	ended := time.Now()
	env.repo.EXPECT().KeepSessionForRestart(gomock.Any(), int64(9), int64(11), nil, ended.UTC(), false).Return(nil)
	id := monoflake.ID(9).String()
	if err := env.controller.UpdateSessionState(t.Context(), entity.UpdateSessionStateRequest{SessionID: id, MachineID: 11, Status: "killed", EndedAt: &ended, Again: true}); err != nil {
		t.Fatal(err)
	}
	env.repo.EXPECT().DeleteSessionStartedAgain(gomock.Any(), int64(9)).Return(nil)
	if err := env.controller.StartedAgain(t.Context(), id); err != nil {
		t.Fatal(err)
	}
}

// A killed session is reported by the kill and again by the process's end; a
// kept one is still there for the second, and its end is counted once.
func TestUpdateSessionStateCountsAKeptEndOnce(t *testing.T) {
	env := newMachineTelemetryEnv(t)
	ended := time.Now()
	kept := model.Session{ID: 500, UserID: testUserID, MachineID: 11, WorkspaceID: testWorkspaceID, Status: "running"}
	env.repo.EXPECT().GetSession(gomock.Any(), int64(500), testUserID).DoAndReturn(
		func(context.Context, int64, int64) (model.Session, error) { return kept, nil }).Times(2)
	env.repo.EXPECT().KeepSessionForRestart(gomock.Any(), int64(500), int64(11), nil, ended.UTC(), false).DoAndReturn(
		func(context.Context, int64, int64, *int, time.Time, bool) error {
			kept.Status, kept.RestartAt = "away", &ended
			return nil
		}).Times(2)
	for range 2 {
		if err := env.controller.UpdateSessionState(t.Context(), entity.UpdateSessionStateRequest{
			SessionID: monoflake.ID(500).String(), MachineID: 11, UserID: testUserIDStr, Status: "killed", EndedAt: &ended, Again: true,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if e := env.only(t); e.Action != entity.ActionMachineSessionClose {
		t.Errorf("counted %+v", e)
	}
}

// The server starting an agent again is no person's doing.
func TestCreateSessionSaysWhoStartedIt(t *testing.T) {
	for restart, want := range map[bool]entity.Actor{false: entity.ActorHuman, true: entity.ActorAgent} {
		env := newMachineTelemetryEnv(t)
		env.idgen.EXPECT().NextID().Return(int64(500)).AnyTimes()
		env.repo.EXPECT().CreateSession(gomock.Any(), gomock.Any(), restart).Return(model.Session{ID: 500, UserID: testUserID, Kind: "claude-code"}, nil)
		if _, err := env.controller.CreateSession(t.Context(), entity.CreateSessionRequest{
			UserID: testUserIDStr, MachineID: monoflake.ID(11).String(), WorkspaceID: monoflake.ID(70).String(), Kind: "claude-code", Restart: restart,
		}); err != nil {
			t.Fatal(err)
		}
		if e := env.only(t); e.Actor != want {
			t.Errorf("restart %v: actor %d, want %d", restart, e.Actor, want)
		}
	}
}

// Only one that ran, or is already kept, and that nobody asked to stop.
func TestStaleSession(t *testing.T) {
	env := newMachineTelemetryEnv(t)
	kept := time.Now()
	env.repo.EXPECT().StaleSessions(gomock.Any(), int64(11), int64(77), "new", gomock.Any()).Return([]model.Session{
		{ID: 1, Status: "running", Mode: "plan", Autocompact: "600k", AllowUnverified: true}, {ID: 2, Status: "running", StopAsked: true},
		{ID: 4, Status: "starting"}, {ID: 5, Status: "away", RestartAt: &kept},
	}, nil).Times(5)
	for id, want := range map[int64]bool{1: true, 2: false, 3: false, 4: false, 5: true} {
		s, err := env.controller.StaleSession(t.Context(), entity.StaleSessionRequest{MachineID: 11, UserID: 77, SessionID: id, TokenKey: "new"})
		if err != nil || (s != nil) != want {
			t.Errorf("session %d: %+v, %v", id, s, err)
		}
		if id == 1 && (s.Mode != "plan" || s.Autocompact != "600k" || !s.AllowUnverified) {
			t.Errorf("it lacks what it was launched with: %+v", s)
		}
	}
	env.repo.EXPECT().StaleSessions(gomock.Any(), int64(11), int64(77), "new", gomock.Any()).Return(nil, errors.New("no database"))
	if s, err := env.controller.StaleSession(t.Context(), entity.StaleSessionRequest{MachineID: 11, UserID: 77, SessionID: 1, TokenKey: "new"}); err == nil || s != nil {
		t.Errorf("%+v, %v", s, err)
	}
}

// A claim is for a while from now.
func TestClaimRestart(t *testing.T) {
	env := newMachineTelemetryEnv(t)
	env.repo.EXPECT().ClaimRestart(gomock.Any(), int64(9), "me", gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, _ int64, _ string, now, until time.Time) (bool, error) {
			if until.Sub(now) != time.Minute || time.Since(now) > time.Second {
				t.Errorf("claimed from %v until %v", now, until)
			}
			return true, nil
		})
	if held, err := env.controller.ClaimRestart(t.Context(), monoflake.ID(9).String(), "me", time.Minute); err != nil || !held {
		t.Errorf("%v, %v", held, err)
	}
	for _, err := range []error{nil, errors.New("no database")} {
		env.repo.EXPECT().ReleaseRestart(gomock.Any(), int64(9), "me").Return(err)
		env.controller.ReleaseRestart(t.Context(), monoflake.ID(9).String(), "me")
	}
}

// A workspace's waiting agents are dropped, all of them or the one named.
func TestForgetRestarts(t *testing.T) {
	env := newMachineTelemetryEnv(t)
	waiting := []model.Session{{ID: 1, Kind: "claude-code"}, {ID: 2, Kind: "acp-gateway", Agent: "codex-acp"}}
	for agent, gone := range map[string][]int64{"": {1, 2}, "codex-acp": {2}, "other": nil} {
		env.repo.EXPECT().RestartingSessions(gomock.Any(), int64(105), int64(77)).Return(waiting, nil)
		for _, id := range gone {
			env.repo.EXPECT().DeleteSessionStartedAgain(gomock.Any(), id).Return(nil)
		}
		env.controller.ForgetRestarts(t.Context(), monoflake.ID(77).String(), monoflake.ID(105).String(), agent)
	}
	env.repo.EXPECT().RestartingSessions(gomock.Any(), int64(105), int64(77)).Return(nil, errors.New("no database"))
	env.controller.ForgetRestarts(t.Context(), monoflake.ID(77).String(), monoflake.ID(105).String(), "")
}

// A stop goes on when it cannot be kept.
func TestRecordStopAsked(t *testing.T) {
	env := newMachineTelemetryEnv(t)
	for _, err := range []error{nil, errors.New("no database")} {
		env.repo.EXPECT().RecordStopAsked(gomock.Any(), int64(9), int64(77)).Return(err)
		env.controller.RecordStopAsked(t.Context(), monoflake.ID(77).String(), monoflake.ID(9).String())
	}
}

// A person's stop is kept, and drops one of the same agent waiting to be
// started. A sign-in runs no agent, so one waiting to be started still is.
func TestKeepStopped(t *testing.T) {
	env := newMachineTelemetryEnv(t)
	user, workspace := monoflake.ID(77).String(), monoflake.ID(105).String()
	waiting := []model.Session{{ID: 1, Kind: "claude-code"}, {ID: 2, Kind: "acp-gateway", Agent: "codex-acp"}}
	env.repo.EXPECT().RecordStopAsked(gomock.Any(), int64(9), int64(77)).Return(nil).Times(3)
	for kind, tc := range map[string]struct {
		agent string
		gone  int64
	}{
		"claude-code": {gone: 1},
		"acp-gateway": {agent: "codex-acp", gone: 2},
	} {
		env.repo.EXPECT().RestartingSessions(gomock.Any(), int64(105), int64(77)).Return(waiting, nil)
		env.repo.EXPECT().DeleteSessionStartedAgain(gomock.Any(), tc.gone).Return(nil)
		env.controller.KeepStopped(t.Context(), user, entity.SessionView{ID: monoflake.ID(9).String(), WorkspaceID: workspace, Kind: kind, Agent: tc.agent})
	}
	env.controller.KeepStopped(t.Context(), user, entity.SessionView{ID: monoflake.ID(9).String(), WorkspaceID: workspace, Kind: model.SessionKindACPLogin})
}

// A server that has yet to restart signs with a replaced secret: to it, none
// is of the former one, so it keeps and names nothing.
func TestOnlyTheStoredSecretMakesASessionStale(t *testing.T) {
	env := newMachineTelemetryEnv(t)
	env.repo.EXPECT().StaleSessions(gomock.Any(), int64(11), int64(77), "old", gomock.Any()).Return([]model.Session{{ID: 3, Status: "running"}}, nil).Times(4)
	env.repo.EXPECT().ReconcileSessions(gomock.Any(), int64(11), gomock.Any(), gomock.Any()).Return(nil)
	env.repo.EXPECT().SessionsOnMachine(gomock.Any(), int64(11), gomock.Any()).Return(nil, nil)
	noDatabase := errors.New("no database")
	former := func(context.Context) (bool, error) { return false, nil }
	unread := func(context.Context) (bool, error) { return false, noDatabase }

	reconcile := entity.ReconcileSessionsRequest{MachineID: 11, UserID: 77, TokenKey: "old", InUse: former}
	if res, err := env.controller.ReconcileSessions(t.Context(), reconcile); err != nil || len(res.Stale)+len(res.Ended) != 0 {
		t.Errorf("%+v, %v", res, err)
	}
	reconcile.InUse = unread
	if _, err := env.controller.ReconcileSessions(t.Context(), reconcile); !errors.Is(err, noDatabase) {
		t.Errorf("went on without knowing: %v", err)
	}
	ask := entity.StaleSessionRequest{MachineID: 11, UserID: 77, SessionID: 3, TokenKey: "old", InUse: former}
	if v, err := env.controller.StaleSession(t.Context(), ask); err != nil || v != nil {
		t.Errorf("%+v, %v", v, err)
	}
	ask.InUse = unread
	if _, err := env.controller.StaleSession(t.Context(), ask); !errors.Is(err, noDatabase) {
		t.Errorf("answered without knowing: %v", err)
	}
	ask.InUse = func(context.Context) (bool, error) { return true, nil }
	env.repo.EXPECT().StaleSessions(gomock.Any(), int64(11), int64(77), "old", gomock.Any()).Return([]model.Session{{ID: 3, Status: "running"}}, nil)
	if v, err := env.controller.StaleSession(t.Context(), ask); err != nil || v == nil {
		t.Errorf("%+v, %v", v, err)
	}
}
