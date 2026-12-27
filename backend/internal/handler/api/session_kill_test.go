// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	machinectrl "github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/daemon/wire"
)

// A daemon socket that accepts whatever it is sent.
type stubDaemonConn struct{}

func (c *stubDaemonConn) Send(wire.Frame) error { return nil }
func (c *stubDaemonConn) Close() error          { return nil }

type killCrud struct {
	crud.Controller
	session entity.SessionView
	// kills records what the handler asked to be counted, so the test can
	// check it was counted once and with the right scope.
	kills []entity.RecordSessionKillRequest
	// kept are the sessions the handler asked to keep stopped, for userID.
	kept []string
}

func (k *killCrud) GetSession(_ context.Context, _ entity.GetSessionRequest) (*entity.GetSessionResponse, error) {
	return &entity.GetSessionResponse{Session: k.session}, nil
}

func (k *killCrud) KeepStopped(_ context.Context, userID string, s entity.SessionView) {
	k.kept = append(k.kept, userID+" "+s.ID+" "+s.WorkspaceID+" "+s.Kind)
}

func (k *killCrud) RecordSessionKill(_ context.Context, req entity.RecordSessionKillRequest) {
	k.kills = append(k.kills, req)
}

func killApp(c crud.Controller, reg *machinectrl.Registry) *fiber.App {
	h := &handler{crud: c, machineRegistry: reg}
	app := fiber.New()
	app.Use(func(ctx fiber.Ctx) error {
		ctx.Locals("user_id", "user-1")
		return ctx.Next()
	})
	app.Delete(_routePathSession, h.killSession())
	return app
}

func runningSession() entity.SessionView {
	return entity.SessionView{
		ID:          monoflake.ID(500).String(),
		MachineID:   monoflake.ID(11).String(),
		WorkspaceID: monoflake.ID(70).String(),
		Kind:        "claude-code",
		Status:      machinectrl.SessionRunning,
	}
}

// Somebody stopping an agent is the count that the close cannot provide: the
// daemon reports the same terminal state whether the agent finished, crashed,
// or was cut short.
func TestKillSessionCountsTheStop(t *testing.T) {
	reg := machinectrl.NewRegistry("pod-a")
	reg.Add(11, &stubDaemonConn{})
	c := &killCrud{session: runningSession()}
	trail := captureAudit(t)

	res, _ := killApp(c, reg).Test(
		httptest.NewRequest(http.MethodDelete, "/sessions/"+monoflake.ID(500).String(), nil))

	if res.StatusCode != http.StatusAccepted {
		t.Fatalf("status = %d, want 202", res.StatusCode)
	}
	trail.one(map[string]any{"action": "machine.terminal.stop", "outcome": "success", "actor": "user", "request_source": "api", "user_id": "user-1",
		"session_id": monoflake.ID(500).String(), "workspace_id": monoflake.ID(70).String(), "machine_id": monoflake.ID(11).String()})
	if len(c.kills) != 1 {
		t.Fatalf("counted %d stops, want exactly 1", len(c.kills))
	}
	if want := "user-1 " + monoflake.ID(500).String() + " " + monoflake.ID(70).String() + " claude-code"; len(c.kept) != 1 || c.kept[0] != want {
		t.Errorf("kept stopped %v, or it would be started again", c.kept)
	}
	got := c.kills[0]
	if got.UserID != "user-1" {
		t.Errorf("userID = %q", got.UserID)
	}
	// The session knows its workspace, so the stop is attributable to it.
	if got.WorkspaceID != monoflake.ID(70).String() {
		t.Errorf("workspaceID = %q", got.WorkspaceID)
	}
	if got.SessionID != monoflake.ID(500).String() {
		t.Errorf("sessionID = %q", got.SessionID)
	}
	if got.Kind != "claude-code" {
		t.Errorf("kind = %q", got.Kind)
	}
}

// A sign-in's stop carries its kind, which is what keeps it from being
// counted as an agent stopped by hand.
func TestKillSessionSaysASignInIsOne(t *testing.T) {
	reg := machinectrl.NewRegistry("pod-a")
	reg.Add(11, &stubDaemonConn{})
	session := runningSession()
	session.Kind = model.SessionKindACPLogin
	c := &killCrud{session: session}

	res, _ := killApp(c, reg).Test(
		httptest.NewRequest(http.MethodDelete, "/sessions/"+monoflake.ID(500).String(), nil))

	if res.StatusCode != http.StatusAccepted {
		t.Fatalf("status = %d, want 202", res.StatusCode)
	}
	if len(c.kills) != 1 || c.kills[0].Kind != model.SessionKindACPLogin {
		t.Errorf("counted %+v, want the sign-in's kind", c.kills)
	}
}

// A kill that never reached a machine did not happen, and counting the attempt
// would make the number mean something else.
func TestKillSessionDoesNotCountARefusal(t *testing.T) {
	// Nothing registered for machine 11, so the request is refused with 409.
	reg := machinectrl.NewRegistry("pod-a")
	c := &killCrud{session: runningSession()}

	res, _ := killApp(c, reg).Test(
		httptest.NewRequest(http.MethodDelete, "/sessions/"+monoflake.ID(500).String(), nil))

	if res.StatusCode != http.StatusConflict {
		t.Fatalf("status = %d, want 409", res.StatusCode)
	}
	if len(c.kills) != 0 {
		t.Errorf("counted %+v, want nothing", c.kills)
	}
}

// A session that is already over is answered as success — the caller asked for
// it to be dead and it is — but nobody stopped anything.
func TestKillSessionDoesNotCountAnAlreadyFinishedSession(t *testing.T) {
	reg := machinectrl.NewRegistry("pod-a")
	reg.Add(11, &stubDaemonConn{})
	session := runningSession()
	session.Status = machinectrl.SessionExited
	c := &killCrud{session: session}

	res, _ := killApp(c, reg).Test(
		httptest.NewRequest(http.MethodDelete, "/sessions/"+monoflake.ID(500).String(), nil))

	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", res.StatusCode)
	}
	if len(c.kills) != 0 {
		t.Errorf("counted %+v, want nothing", c.kills)
	}
}

// A daemon socket that has gone away under us.
type brokenDaemonConn struct{}

func (c *brokenDaemonConn) Send(wire.Frame) error { return errors.New("broken pipe") }
func (c *brokenDaemonConn) Close() error          { return nil }

// The kill that cannot be delivered says which way it failed.
func TestKillSessionUndelivered(t *testing.T) {
	broken := machinectrl.NewRegistry("pod-a")
	broken.Add(11, &brokenDaemonConn{})
	for name, tc := range map[string]struct {
		reg  *machinectrl.Registry
		want int
	}{
		"no machine connections": {nil, http.StatusServiceUnavailable},
		"socket broken":          {broken, http.StatusBadGateway},
	} {
		c := &killCrud{session: runningSession()}
		res, _ := killApp(c, tc.reg).Test(
			httptest.NewRequest(http.MethodDelete, "/sessions/"+monoflake.ID(500).String(), nil))
		if res.StatusCode != tc.want || len(c.kills) != 0 {
			t.Errorf("%s: status = %d, kills %v", name, res.StatusCode, c.kills)
		}
	}
}

type mayRestart struct {
	agentLauncher
	asked []string
	err   error
}

func (m *mayRestart) MayRestart(_ context.Context, userID, sessionID string) error {
	m.asked = append(m.asked, userID+" "+sessionID)
	return m.err
}

// A stop for a restart is refused when the agent could not start again, and
// then nothing was asked to stop. Any other stop is never asked about.
func TestKillSessionForARestart(t *testing.T) {
	id := monoflake.ID(500).String()
	for name, tc := range map[string]struct {
		query         string
		err           error
		status, asked int
	}{
		"could start again":     {"?restart=true", nil, http.StatusAccepted, 1},
		"could not start again": {"?restart=true", &addon.Refusal{Status: http.StatusForbidden, Message: "No more agents."}, http.StatusForbidden, 1},
		"a plain stop":          {"", errors.New("not asked"), http.StatusAccepted, 0},
	} {
		t.Run(name, func(t *testing.T) {
			reg := machinectrl.NewRegistry("pod-a")
			reg.Add(11, &stubDaemonConn{})
			c, l := &killCrud{session: runningSession()}, &mayRestart{err: tc.err}
			h := &handler{crud: c, machineRegistry: reg, launcher: l}
			app := fiber.New()
			app.Use(func(ctx fiber.Ctx) error {
				ctx.Locals("user_id", "user-1")
				return ctx.Next()
			})
			app.Delete(_routePathSession, h.killSession())
			res, err := app.Test(httptest.NewRequest(http.MethodDelete, "/sessions/"+id+tc.query, nil))
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(res.Body)
			if res.StatusCode != tc.status || len(l.asked) != tc.asked || tc.asked == 1 && l.asked[0] != "user-1 "+id {
				t.Errorf("status %d, asked %v, said %s", res.StatusCode, l.asked, body)
			}
			stopped := tc.status == http.StatusAccepted
			if (len(c.kills) == 1) != stopped || (len(c.kept) == 1) != stopped {
				t.Errorf("counted %v, kept stopped %v", c.kills, c.kept)
			}
			if !stopped && !strings.Contains(string(body), "No more agents.") {
				t.Errorf("said %s", body)
			}
		})
	}
}
