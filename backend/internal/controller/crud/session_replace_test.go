// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// A session that replaces another is written in its place, as a person's act,
// and refused where the other is not there to replace.
func TestCreateSessionInAnothersPlace(t *testing.T) {
	env := newMachineTelemetryEnv(t)
	env.idgen.EXPECT().NextID().Return(int64(42)).AnyTimes()
	rq := entity.CreateSessionRequest{
		UserID: monoflake.ID(7).String(), MachineID: monoflake.ID(5).String(), WorkspaceID: monoflake.ID(1).String(),
		Kind: "claude-code", Replaces: monoflake.ID(41).String(),
	}
	replace := func() *gomock.Call {
		return env.repo.EXPECT().ReplaceSession(gomock.Any(), int64(41), gomock.Any())
	}

	replace().DoAndReturn(func(_ context.Context, _ int64, s model.Session) (model.Session, bool, error) { return s, true, nil })
	res, err := env.controller.CreateSession(t.Context(), rq)
	if err != nil || res.Session.ID != monoflake.ID(42).String() || res.Session.Status != "starting" {
		t.Fatalf("created %+v, %v", res, err)
	}
	if e := env.only(t); e.Action != entity.ActionMachineSessionCreate || e.Actor != entity.ActorHuman {
		t.Errorf("published %+v", e)
	}

	replace().Return(model.Session{}, false, nil)
	_, err = env.controller.CreateSession(t.Context(), rq)
	var le *entity.LaunchError
	if !errors.As(err, &le) || le.Kind != entity.ErrLaunchBusy || le.Message != entity.NotRestartable {
		t.Errorf("err = %v", err)
	}
	down := errors.New("database unavailable")
	replace().Return(model.Session{}, false, down)
	if _, err := env.controller.CreateSession(t.Context(), rq); !errors.Is(err, down) {
		t.Errorf("err = %v", err)
	}
	if len(*env.events) != 1 {
		t.Errorf("published %+v", *env.events)
	}
}

func TestTakeBackReplaced(t *testing.T) {
	env := newMachineTelemetryEnv(t)
	env.repo.EXPECT().ResumeSession(gomock.Any(), int64(41), int64(5)).Return(true, nil)
	env.controller.TakeBackReplaced(t.Context(), monoflake.ID(41).String(), 5)
	// A failure is only logged: a heartbeat naming the session does the same.
	env.repo.EXPECT().ResumeSession(gomock.Any(), int64(41), int64(5)).Return(false, errors.New("no database"))
	env.controller.TakeBackReplaced(t.Context(), monoflake.ID(41).String(), 5)
}

func TestASessionSaysItWasAskedToStop(t *testing.T) {
	if v := toSessionView(model.Session{StopAsked: true}); !v.StopAsked {
		t.Error("the view dropped it")
	}
}
