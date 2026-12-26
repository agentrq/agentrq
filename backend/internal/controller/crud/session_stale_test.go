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

func ids(sessions []entity.SessionView) []int64 {
	var out []int64
	for _, s := range sessions {
		out = append(out, monoflake.IDFromBase62(s.ID).Int64())
	}
	return out
}

// Of the agents whose token the server refuses, those the machine runs are
// named to be stopped, and those it no longer runs to be started, but for one
// somebody asked to stop, or whose row is kept as it only just started. One that was away counts once it is taken back.
func TestReconcileSessionsNamesTheAgentsToStartAgain(t *testing.T) {
	env := newMachineTelemetryEnv(t)
	named := []int64{1, 2, 5, 6}
	env.repo.EXPECT().StaleSessions(gomock.Any(), int64(11), "new").Return([]model.Session{{ID: 1}, {ID: 2, StopAsked: true}, {ID: 3}, {ID: 4, StopAsked: true},
		{ID: 7, Status: "starting", CreatedAt: time.Now()}, {ID: 8, Status: "starting", CreatedAt: time.Now().Add(-time.Hour)}, {ID: 9, Status: "again"}}, nil)
	// Kept before the rows of those that ended are deleted.
	gomock.InOrder(
		env.repo.EXPECT().UpdateSessionState(gomock.Any(), int64(3), gomock.Any(), "again", nil, gomock.Any(), false).Return(nil),
		env.repo.EXPECT().UpdateSessionState(gomock.Any(), int64(8), gomock.Any(), "again", nil, gomock.Any(), false).Return(nil),
		env.repo.EXPECT().ReconcileSessions(gomock.Any(), int64(11), named, gomock.Any()).Return(nil),
	)
	env.repo.EXPECT().SessionsOnMachine(gomock.Any(), int64(11), named).Return([]model.Session{
		{ID: 1, Status: "running"}, {ID: 2, Status: "running"},
		{ID: 5, UserID: 77, WorkspaceID: 105, Status: "away", TokenKey: "former"}, {ID: 6, UserID: 77, WorkspaceID: 106, Status: "away", TokenKey: "new"},
	}, nil)
	env.repo.EXPECT().GetWorkspace(gomock.Any(), gomock.Any(), int64(77)).Return(model.Workspace{}, nil).Times(2)
	env.repo.EXPECT().ActiveSessionsForWorkspace(gomock.Any(), gomock.Any(), int64(77)).Return(nil, nil).Times(2)
	env.repo.EXPECT().ResumeSession(gomock.Any(), gomock.Any(), int64(11)).Return(true, nil).Times(2)

	res, err := env.controller.ReconcileSessions(t.Context(), entity.ReconcileSessionsRequest{MachineID: 11, Running: named, TokenKey: "new"})
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(res.Stale); !reflect.DeepEqual(got, []int64{1, 2, 5}) {
		t.Errorf("to stop: %v", got)
	}
	if got := ids(res.Ended); !reflect.DeepEqual(got, []int64{3, 8, 9}) {
		t.Errorf("to start: %v", got)
	}

	env.repo.EXPECT().StaleSessions(gomock.Any(), int64(11), "new").Return(nil, errors.New("no database"))
	if _, err := env.controller.ReconcileSessions(t.Context(), entity.ReconcileSessionsRequest{MachineID: 11, TokenKey: "new"}); err == nil {
		t.Error("it went on without them")
	}
	env.repo.EXPECT().StaleSessions(gomock.Any(), int64(11), "new").Return([]model.Session{{ID: 3}}, nil)
	env.repo.EXPECT().UpdateSessionState(gomock.Any(), int64(3), gomock.Any(), "again", nil, gomock.Any(), false).Return(errors.New("no database"))
	if _, err := env.controller.ReconcileSessions(t.Context(), entity.ReconcileSessionsRequest{MachineID: 11, TokenKey: "new"}); err == nil {
		t.Error("it deleted a session it could not keep")
	}
}

// An ended session whose agent starts again is kept until that is settled.
func TestUpdateSessionStateKeepsOneToStartAgain(t *testing.T) {
	env := newMachineTelemetryEnv(t)
	env.repo.EXPECT().UpdateSessionState(gomock.Any(), int64(9), int64(11), "again", nil, nil, false).Return(nil)
	id := monoflake.ID(9).String()
	if err := env.controller.UpdateSessionState(t.Context(), entity.UpdateSessionStateRequest{SessionID: id, MachineID: 11, Status: "killed", Again: true}); err != nil {
		t.Fatal(err)
	}
	env.repo.EXPECT().DeleteSessionStartedAgain(gomock.Any(), int64(9)).Return(nil)
	if err := env.controller.StartedAgain(t.Context(), id); err != nil {
		t.Fatal(err)
	}
}

func TestStaleSession(t *testing.T) {
	env := newMachineTelemetryEnv(t)
	env.repo.EXPECT().StaleSessions(gomock.Any(), int64(11), "new").Return([]model.Session{{ID: 1, Mode: "plan", Autocompact: "600k", AllowUnverified: true}, {ID: 2, StopAsked: true}}, nil).Times(3)
	for id, want := range map[int64]bool{1: true, 2: false, 3: false} {
		s, err := env.controller.StaleSession(t.Context(), entity.StaleSessionRequest{MachineID: 11, SessionID: id, TokenKey: "new"})
		if err != nil || (s != nil) != want {
			t.Errorf("session %d: %+v, %v", id, s, err)
		}
		if want && (s.Mode != "plan" || s.Autocompact != "600k" || !s.AllowUnverified) {
			t.Errorf("it lacks what it was launched with: %+v", s)
		}
	}
	env.repo.EXPECT().StaleSessions(gomock.Any(), int64(11), "new").Return(nil, errors.New("no database"))
	if s, err := env.controller.StaleSession(t.Context(), entity.StaleSessionRequest{MachineID: 11, SessionID: 1, TokenKey: "new"}); err == nil || s != nil {
		t.Errorf("%+v, %v", s, err)
	}
}

// A stop goes on when it cannot be kept.
func TestRecordStopAsked(t *testing.T) {
	env := newMachineTelemetryEnv(t)
	for _, err := range []error{nil, errors.New("no database")} {
		env.repo.EXPECT().RecordStopAsked(gomock.Any(), int64(9), int64(77)).Return(err)
		env.controller.RecordStopAsked(t.Context(), monoflake.ID(77).String(), monoflake.ID(9).String())
	}
}
