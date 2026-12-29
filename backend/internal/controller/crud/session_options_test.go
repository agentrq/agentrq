// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	mock_pubsub "github.com/agentrq/agentrq/backend/internal/service/mocks/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
)

// The model or effort last typed into a Claude Code is kept on its session,
// which is the person's own; one that names no session or no person is refused.
func TestRecordSessionOptions(t *testing.T) {
	env := newTestController(t)
	uid := monoflake.IDFromBase62(testUserBase62).Int64()
	env.repo.EXPECT().RecordSessionOptions(gomock.Any(), int64(77), uid, "sonnet", "").Return(nil)
	if err := env.controller.RecordSessionOptions(t.Context(), entity.RecordSessionOptionsRequest{
		UserID: testUserBase62, SessionID: monoflake.ID(77).String(), Model: "sonnet",
	}); err != nil {
		t.Fatal(err)
	}
	for _, rq := range []entity.RecordSessionOptionsRequest{
		{SessionID: monoflake.ID(77).String(), Model: "sonnet"},
		{UserID: testUserBase62, Model: "sonnet"},
	} {
		if err := env.controller.RecordSessionOptions(t.Context(), rq); err == nil {
			t.Errorf("%+v was recorded", rq)
		}
	}
}

// Whether a session's agent asks is kept on the reporting machine's session,
// and names its workspace for the pages to be told; one with none names none.
func TestRecordSessionAsking(t *testing.T) {
	env := newTestController(t)
	env.repo.EXPECT().RecordSessionAsking(gomock.Any(), int64(9), int64(11), true).Return(model.Session{ID: 9, WorkspaceID: 7}, false, nil)
	env.repo.EXPECT().RecordSessionAsking(gomock.Any(), int64(10), int64(11), false).Return(model.Session{ID: 10}, true, nil)
	env.repo.EXPECT().RecordSessionAsking(gomock.Any(), int64(12), int64(11), true).Return(model.Session{}, false, errors.New("database is down"))
	env.repo.EXPECT().RecordSessionAsking(gomock.Any(), int64(13), int64(11), true).Return(model.Session{ID: 13, WorkspaceID: 7, Kind: model.SessionKindACPLogin}, true, nil)

	rs, err := env.controller.RecordSessionAsking(t.Context(), entity.RecordSessionAskingRequest{MachineID: 11, SessionID: 9, Asking: true})
	if err != nil || rs.WorkspaceID != monoflake.ID(7).String() {
		t.Errorf("rs, err = %+v, %v", rs, err)
	}
	rs, err = env.controller.RecordSessionAsking(t.Context(), entity.RecordSessionAskingRequest{MachineID: 11, SessionID: 10})
	if err != nil || rs.WorkspaceID != "" {
		t.Errorf("rs, err = %+v, %v", rs, err)
	}
	if _, err := env.controller.RecordSessionAsking(t.Context(), entity.RecordSessionAskingRequest{MachineID: 11, SessionID: 12, Asking: true}); err == nil {
		t.Error("a failed record was not said")
	}
	// A sign-in's prompt names no workspace: no agent there is asking.
	rs, err = env.controller.RecordSessionAsking(t.Context(), entity.RecordSessionAskingRequest{MachineID: 11, SessionID: 13, Asking: true})
	if err != nil || rs.WorkspaceID != "" {
		t.Errorf("a sign-in's question: rs, err = %+v, %v", rs, err)
	}
}

// A question that starts waiting is announced once, for the notifications;
// one said again, one that stops, and one with no workspace are not.
func TestRecordSessionAsking_AnnouncesANewQuestion(t *testing.T) {
	env := newTestController(t)
	var events []entity.CRUDEvent
	ps := mock_pubsub.NewMockService(gomock.NewController(t))
	ps.EXPECT().Publish(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, req pubsub.PublishRequest) (*pubsub.PublishResponse, error) {
			events = append(events, req.Event.(entity.CRUDEvent))
			return &pubsub.PublishResponse{}, nil
		}).AnyTimes()
	env.controller.(*controller).pubsub = ps
	env.repo.EXPECT().ListLiveSessionsByUser(gomock.Any(), int64(3)).Return(nil, errors.New("database is down"))
	gomock.InOrder(
		env.repo.EXPECT().RecordSessionAsking(gomock.Any(), int64(9), int64(11), true).Return(model.Session{ID: 9, UserID: 3, WorkspaceID: 7}, true, nil),
		env.repo.EXPECT().RecordSessionAsking(gomock.Any(), int64(9), int64(11), true).Return(model.Session{ID: 9, UserID: 3, WorkspaceID: 7}, false, nil),
		env.repo.EXPECT().RecordSessionAsking(gomock.Any(), int64(9), int64(11), false).Return(model.Session{ID: 9, UserID: 3, WorkspaceID: 7}, true, nil),
		env.repo.EXPECT().RecordSessionAsking(gomock.Any(), int64(10), int64(11), true).Return(model.Session{ID: 10, UserID: 3}, true, nil),
	)
	for _, rq := range []entity.RecordSessionAskingRequest{
		{MachineID: 11, SessionID: 9, Asking: true},
		{MachineID: 11, SessionID: 9, Asking: true},
		{MachineID: 11, SessionID: 9},
		{MachineID: 11, SessionID: 10, Asking: true},
	} {
		if _, err := env.controller.RecordSessionAsking(t.Context(), rq); err != nil {
			t.Fatal(err)
		}
	}
	want := entity.CRUDEvent{
		Action: entity.ActionSessionAsking, WorkspaceID: 7, UserID: 3,
		ResourceType: entity.ResourceSession, ResourceID: 9, Actor: entity.ActorAgent, Origin: entity.OriginAPI,
	}
	if len(events) != 1 || events[0] != want {
		t.Errorf("events = %+v, want one %+v", events, want)
	}
}

// A quiet session's end is told, as no heartbeat names it again.
func TestUpdateSessionState_SaysAQuietSessionEnded(t *testing.T) {
	since := time.Now().Add(-time.Hour)
	quiet := model.Session{ID: 9, UserID: 3, MachineID: 11, WorkspaceID: 7, QuietSince: &since}
	for name, tc := range map[string]struct {
		row    model.Session
		status string
		want   bool
	}{
		"it ends":   {quiet, "killed", true},
		"it runs":   {quiet, "running", false},
		"not quiet": {model.Session{ID: 9, UserID: 3, MachineID: 11, WorkspaceID: 7}, "killed", false},
	} {
		env := newMachineTelemetryEnv(t)
		env.repo.EXPECT().GetSession(gomock.Any(), int64(9), int64(3)).Return(tc.row, nil)
		env.repo.EXPECT().UpdateSessionState(gomock.Any(), int64(9), int64(11), tc.status, nil, nil, false).Return(nil)
		env.repo.EXPECT().DeleteFinishedSession(gomock.Any(), int64(9)).Return(nil).AnyTimes()
		var told []string
		_ = env.controller.UpdateSessionState(t.Context(), entity.UpdateSessionStateRequest{
			SessionID: monoflake.ID(9).String(), MachineID: 11, UserID: monoflake.ID(3).String(), Status: tc.status,
			NoAnswerEnded: func(ws string) { told = append(told, ws) },
		})
		if tc.want != (len(told) == 1) || tc.want && told[0] != monoflake.ID(7).String() {
			t.Errorf("%s: told %v", name, told)
		}
	}
}

// A gateway's end is told with its agent: killed, it said no goodbye.
func TestUpdateSessionState_SaysAGatewayEnded(t *testing.T) {
	gateway := model.Session{ID: 9, UserID: 3, MachineID: 11, WorkspaceID: 7, Kind: "acp-gateway", Agent: "codex-acp"}
	claude := gateway
	claude.Kind = "claude-code"
	for name, tc := range map[string]struct {
		row    model.Session
		status string
		want   []string
	}{
		"it ends":     {gateway, "exited", []string{"7 codex-acp"}},
		"it runs":     {gateway, "running", nil},
		"Claude Code": {claude, "exited", nil},
	} {
		env := newMachineTelemetryEnv(t)
		env.repo.EXPECT().GetSession(gomock.Any(), int64(9), int64(3)).Return(tc.row, nil)
		env.repo.EXPECT().UpdateSessionState(gomock.Any(), int64(9), int64(11), tc.status, nil, nil, false).Return(nil)
		env.repo.EXPECT().DeleteFinishedSession(gomock.Any(), int64(9)).Return(nil).AnyTimes()
		var told []string
		_ = env.controller.UpdateSessionState(t.Context(), entity.UpdateSessionStateRequest{
			SessionID: monoflake.ID(9).String(), MachineID: 11, UserID: monoflake.ID(3).String(), Status: tc.status,
			GatewayEnded: func(ws int64, agent string) { told = append(told, fmt.Sprint(ws, " ", agent)) },
		})
		if !slices.Equal(told, tc.want) {
			t.Errorf("%s: told %q, want %q", name, told, tc.want)
		}
	}
}

// A session that ends with a question waiting says so, once its end is kept.
func TestUpdateSessionState_SaysAWaitingQuestionEnded(t *testing.T) {
	waits := model.Session{ID: 9, UserID: 3, MachineID: 11, WorkspaceID: 7, Asking: true}
	now := time.Now()
	kept, login, silent := waits, waits, waits
	kept.RestartAt = &now
	login.Kind = model.SessionKindACPLogin
	silent.Asking = false
	for name, tc := range map[string]struct {
		row    model.Session
		status string
		err    error
		want   bool
		live   []model.Session
	}{
		"it ends":                  {waits, "killed", nil, true, nil},
		"kept to be started again": {kept, "exited", nil, true, nil},
		"it runs":                  {waits, "running", nil, false, nil},
		"no question waits":        {silent, "killed", nil, false, nil},
		"a sign-in":                {login, "killed", nil, false, nil},
		"the end is not kept":      {waits, "killed", errors.New("database is down"), false, nil},
		// The workspace still waits for a person, so its pages are not told
		// otherwise.
		"another of the workspace asks": {waits, "killed", nil, false, []model.Session{{ID: 8, WorkspaceID: 7, Asking: true}}},
		"one elsewhere asks":            {waits, "killed", nil, true, []model.Session{waits, {ID: 8, WorkspaceID: 5, Asking: true}}},
	} {
		env := newMachineTelemetryEnv(t)
		env.repo.EXPECT().GetSession(gomock.Any(), int64(9), int64(3)).Return(tc.row, nil)
		env.repo.EXPECT().UpdateSessionState(gomock.Any(), int64(9), int64(11), tc.status, nil, nil, false).Return(tc.err)
		env.repo.EXPECT().DeleteFinishedSession(gomock.Any(), int64(9)).Return(nil).AnyTimes()
		env.repo.EXPECT().ListLiveSessionsByUser(gomock.Any(), int64(3)).Return(tc.live, nil).AnyTimes()
		var told []string
		_ = env.controller.UpdateSessionState(t.Context(), entity.UpdateSessionStateRequest{
			SessionID: monoflake.ID(9).String(), MachineID: 11, UserID: monoflake.ID(3).String(), Status: tc.status,
			QuestionEnded: func(ws string) { told = append(told, ws) },
		})
		if tc.want != (len(told) == 1) || tc.want && told[0] != monoflake.ID(7).String() {
			t.Errorf("%s: told %v", name, told)
		}
	}
}

// One agent's question answered leaves the workspace asking while another's
// still waits.
func TestRecordSessionAsking_SaysWhetherAnotherStillAsks(t *testing.T) {
	env := newTestController(t)
	answered := model.Session{ID: 9, UserID: 3, WorkspaceID: 7}
	env.repo.EXPECT().RecordSessionAsking(gomock.Any(), int64(9), int64(11), false).Return(answered, true, nil).Times(2)
	env.repo.EXPECT().ListLiveSessionsByUser(gomock.Any(), int64(3)).Return([]model.Session{{ID: 8, WorkspaceID: 7, Asking: true}}, nil)
	env.repo.EXPECT().ListLiveSessionsByUser(gomock.Any(), int64(3)).Return([]model.Session{{ID: 8, WorkspaceID: 7}}, nil)
	for _, want := range []bool{true, false} {
		rs, err := env.controller.RecordSessionAsking(t.Context(), entity.RecordSessionAskingRequest{MachineID: 11, SessionID: 9})
		if err != nil || rs.StillAsking != want {
			t.Errorf("StillAsking: rs, err = %+v, %v; want %v", rs, err, want)
		}
	}
}

// A held machine is believed only of a session its account asked it to stop.
func TestUpdateSessionState_OnlyOneAskedToStop(t *testing.T) {
	down := errors.New("down")
	for name, tc := range map[string]struct {
		row  model.Session
		err  error
		want error
	}{
		"asked to stop":    {model.Session{ID: 9, UserID: 3, MachineID: 11, StopAsked: true}, nil, nil},
		"not asked":        {model.Session{ID: 9, UserID: 3, MachineID: 11}, nil, entity.ErrNotFound},
		"another machines": {model.Session{ID: 9, UserID: 3, MachineID: 12, StopAsked: true}, nil, entity.ErrNotFound},
		"unreadable":       {model.Session{}, down, down},
	} {
		env := newMachineTelemetryEnv(t)
		env.repo.EXPECT().GetSession(gomock.Any(), int64(9), int64(3)).Return(tc.row, tc.err).MinTimes(1)
		if tc.want == nil {
			env.repo.EXPECT().UpdateSessionState(gomock.Any(), int64(9), int64(11), "killed", nil, nil, false).Return(nil)
			env.repo.EXPECT().DeleteFinishedSession(gomock.Any(), int64(9)).Return(nil)
		}
		err := env.controller.UpdateSessionState(t.Context(), entity.UpdateSessionStateRequest{
			SessionID: monoflake.ID(9).String(), MachineID: 11, UserID: monoflake.ID(3).String(), Status: "killed", OnlyStopAsked: true,
		})
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A report of another machine's session changes, counts and ends nothing.
func TestUpdateSessionState_TakesOnlyItsOwnMachines(t *testing.T) {
	for _, status := range []string{"starting", "running", "killed"} {
		env := newTestController(t)
		env.repo.EXPECT().GetSession(gomock.Any(), int64(9), testUserID).
			Return(model.Session{ID: 9, MachineID: 11, WorkspaceID: 7}, nil)
		err := env.controller.UpdateSessionState(t.Context(), entity.UpdateSessionStateRequest{
			SessionID: monoflake.ID(9).String(), MachineID: 12, UserID: testUserIDStr, Status: status,
		})
		if !errors.Is(err, entity.ErrOtherMachine) {
			t.Errorf("%s: err = %v", status, err)
		}
	}
}
