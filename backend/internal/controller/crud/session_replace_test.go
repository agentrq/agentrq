// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"testing"
	"time"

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
		Kind: "claude-code", Replaces: monoflake.ID(41).String(), ReplacesHolder: "a",
	}
	replace := func() *gomock.Call {
		return env.repo.EXPECT().ReplaceSession(gomock.Any(), int64(41), "a", gomock.Any())
	}

	replace().DoAndReturn(func(_ context.Context, _ int64, _ string, s model.Session) (model.Session, bool, error) {
		return s, true, nil
	})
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

// The mark is written for as long as asked, and given up without fuss.
func TestMarkAndAbandonARestart(t *testing.T) {
	env := newMachineTelemetryEnv(t)
	env.repo.EXPECT().MarkSessionRestarting(gomock.Any(), int64(41), int64(7), "a", true, gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, _, _ int64, _ string, _ bool, now, until time.Time) (bool, error) {
			if until.Sub(now) != time.Minute || now.Location() != time.UTC {
				t.Errorf("marked from %v to %v", now, until)
			}
			return true, nil
		})
	ok, err := env.controller.MarkSessionRestarting(t.Context(), monoflake.ID(7).String(), monoflake.ID(41).String(), "a", true, time.Minute)
	if !ok || err != nil {
		t.Errorf("marked %v, %v", ok, err)
	}
	env.repo.EXPECT().AbandonSessionRestart(gomock.Any(), int64(41), "a").Return(nil)
	env.controller.AbandonRestart(t.Context(), monoflake.ID(41).String(), "a")
	// A failure is only logged: the mark runs out by itself.
	env.repo.EXPECT().AbandonSessionRestart(gomock.Any(), int64(41), "a").Return(errors.New("no database"))
	env.controller.AbandonRestart(t.Context(), monoflake.ID(41).String(), "a")
}

// The end of a session held for a restart is reported twice, and counted once.
func TestAHeldSessionsEndIsCountedOnce(t *testing.T) {
	env := newMachineTelemetryEnv(t)
	row := model.Session{ID: 41, UserID: 7, MachineID: 5, WorkspaceID: 1, Status: "running"}
	env.repo.EXPECT().GetSession(gomock.Any(), int64(41), int64(7)).DoAndReturn(
		func(context.Context, int64, int64) (model.Session, error) { return row, nil }).Times(2)
	env.repo.EXPECT().UpdateSessionState(gomock.Any(), int64(41), int64(5), "killed", gomock.Any(), gomock.Any(), false).DoAndReturn(
		func(_ context.Context, _, _ int64, _ string, _ *int, at *time.Time, _ bool) error {
			row.EndedAt = at
			return nil
		}).Times(2)
	env.repo.EXPECT().DeleteFinishedSession(gomock.Any(), int64(41)).Return(nil).Times(2)
	now := time.Now()
	rq := entity.UpdateSessionStateRequest{
		SessionID: monoflake.ID(41).String(), UserID: monoflake.ID(7).String(), MachineID: 5, Status: "killed", EndedAt: &now,
	}
	for range 2 {
		if err := env.controller.UpdateSessionState(t.Context(), rq); err != nil {
			t.Fatal(err)
		}
	}
	if e := env.only(t); e.Action != entity.ActionMachineSessionClose {
		t.Errorf("published %+v", e)
	}
}

// A session is being restarted while its mark lasts, and a claim to start one
// again is no such mark.
func TestRestarting(t *testing.T) {
	past, later := time.Now().Add(-time.Second), time.Now().Add(time.Minute)
	for name, c := range map[string]struct {
		s    model.Session
		want bool
	}{
		"marked":         {model.Session{RestartUntil: &later}, true},
		"run out":        {model.Session{RestartUntil: &past}, false},
		"never marked":   {model.Session{}, false},
		"to start again": {model.Session{RestartAt: &past, RestartUntil: &later}, false},
	} {
		if got := restarting(c.s); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestASessionSaysItIsBeingRestarted(t *testing.T) {
	later := time.Now().Add(time.Minute)
	if v := toSessionView(model.Session{RestartUntil: &later}); !v.Restarting {
		t.Error("the view dropped it")
	}
}

func TestASessionSaysItWasAskedToStop(t *testing.T) {
	if v := toSessionView(model.Session{StopAsked: true}); !v.StopAsked {
		t.Error("the view dropped it")
	}
}
