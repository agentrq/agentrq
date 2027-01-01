// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	machinectrl "github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
	"github.com/agentrq/agentrq/daemon/wire"
)

// A daemon socket that accepts whatever it is sent.
type stubDaemonConn struct{}

func (c *stubDaemonConn) Send(wire.Frame) error { return nil }
func (c *stubDaemonConn) Close() error          { return nil }

type killCrud struct {
	crud.Controller
	session entity.SessionView
	// unread is what reading the session answers, when set.
	unread error
	// kills records what the handler asked to be counted, so the test can
	// check it was counted once and with the right scope.
	kills []entity.RecordSessionKillRequest
	// kept are the sessions the handler asked to keep stopped, for userID.
	kept []string
}

func (k *killCrud) GetSession(_ context.Context, _ entity.GetSessionRequest) (*entity.GetSessionResponse, error) {
	if k.unread != nil {
		return nil, k.unread
	}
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
		signedin.Set(ctx, "user-1", "user-1")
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

// A daemon that says it could not stop the agent.
type stillRunningDaemon struct{ reg *machinectrl.Registry }

func (c *stillRunningDaemon) Send(f wire.Frame) error {
	ctl, err := wire.ParseControl(f)
	if err != nil {
		return err
	}
	go c.reg.Deliver(wire.Control{ID: ctl.ID, Op: wire.OpStopResult,
		Body: []byte(`{"sessionId":500,"error":"kill: permission denied"}`)})
	return nil
}
func (c *stillRunningDaemon) Close() error { return nil }

// The person who pressed Stop reads why the agent is still running.
func TestKillSessionSaysTheAgentIsStillRunning(t *testing.T) {
	reg := machinectrl.NewRegistry("pod-a")
	daemon := &stillRunningDaemon{reg: reg}
	reg.Add(11, daemon)
	reg.SetCapabilities(11, daemon, []string{wire.CapabilityStopResult})
	c := &killCrud{session: runningSession()}

	res, err := killApp(c, reg).Test(
		httptest.NewRequest(http.MethodDelete, "/sessions/"+monoflake.ID(500).String(), nil))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusConflict || !strings.Contains(string(body), "is still running: kill: permission denied") {
		t.Errorf("answered %d %s", res.StatusCode, body)
	}
	if len(c.kills) != 0 {
		t.Errorf("counted %+v, want nothing", c.kills)
	}
}

// swapped is a session a restart replaces between the page's read of it and
// the save of the wish to stop it.
type swapped struct {
	killCrud
	next  entity.SessionView
	none  bool // nothing took its place
	asked []entity.ActiveSessionRequest
}

func (s *swapped) GetSession(context.Context, entity.GetSessionRequest) (*entity.GetSessionResponse, error) {
	if len(s.kept) > 0 {
		return nil, entity.ErrNotFound
	}
	return &entity.GetSessionResponse{Session: s.session}, nil
}

func (s *swapped) ActiveSessionsForWorkspace(_ context.Context, req entity.ActiveSessionRequest) (*entity.ActiveSessionsResponse, error) {
	s.asked = append(s.asked, req)
	if s.none {
		return &entity.ActiveSessionsResponse{}, nil
	}
	return &entity.ActiveSessionsResponse{Sessions: []entity.SessionView{s.next}}, nil
}

func TestKillSessionStopsWhatReplacedIt(t *testing.T) {
	reg := machinectrl.NewRegistry("pod-a")
	daemon := &recordingDaemonConn{}
	reg.Add(11, daemon)
	c := &swapped{killCrud: killCrud{session: runningSession()}, next: runningSession()}
	c.next.ID = monoflake.ID(501).String()

	res, err := killApp(c, reg).Test(httptest.NewRequest(http.MethodDelete, "/sessions/"+monoflake.ID(500).String(), nil))
	if err != nil || res.StatusCode != http.StatusAccepted {
		t.Fatalf("%v, %v", res, err)
	}
	if len(c.asked) != 1 || c.asked[0].UserID != "user-1" || c.asked[0].WorkspaceID != c.session.WorkspaceID || c.asked[0].Agent != "claude-code" {
		t.Errorf("asked %+v", c.asked)
	}
	if len(c.kept) != 2 || !strings.Contains(c.kept[1], c.next.ID) {
		t.Errorf("kept %v", c.kept)
	}
	var kill wire.KillSession
	if sent := daemon.ops(t); len(sent) != 1 || json.Unmarshal(sent[0].Body, &kill) != nil || kill.SessionID != 501 {
		t.Errorf("sent %+v", sent)
	}
	if len(c.kills) != 1 || c.kills[0].SessionID != c.next.ID {
		t.Errorf("counted %+v", c.kills)
	}
}

// One that is gone with nothing in its place had ended: the kill goes out for
// it as before.
func TestKillSessionOfOneThatEndedMeanwhile(t *testing.T) {
	reg := machinectrl.NewRegistry("pod-a")
	daemon := &recordingDaemonConn{}
	reg.Add(11, daemon)
	c := &swapped{killCrud: killCrud{session: runningSession()}, none: true}

	res, err := killApp(c, reg).Test(httptest.NewRequest(http.MethodDelete, "/sessions/"+monoflake.ID(500).String(), nil))
	if err != nil || res.StatusCode != http.StatusAccepted || len(c.kept) != 1 || len(daemon.ops(t)) != 1 {
		t.Errorf("%v, %v; kept %v", res, err, c.kept)
	}
}

// A daemon that takes an interrupt, and keeps what it was sent.
type interruptDaemon struct{ sent []wire.Frame }

func (c *interruptDaemon) Send(f wire.Frame) error { c.sent = append(c.sent, f); return nil }
func (c *interruptDaemon) Close() error            { return nil }

// Esc goes to a running session's machine, and the person reads why when it
// could not.
func TestInterruptSession(t *testing.T) {
	registry := func(conn machinectrl.Conn, capabilities ...string) *machinectrl.Registry {
		reg := machinectrl.NewRegistry("pod-a")
		if conn != nil {
			reg.Add(11, conn)
			reg.SetCapabilities(11, conn, capabilities)
		}
		return reg
	}
	trail := captureAudit(t)
	takes := &interruptDaemon{}
	ended := runningSession()
	ended.Status = machinectrl.SessionExited
	for name, tc := range map[string]struct {
		reg     *machinectrl.Registry
		session entity.SessionView
		want    int
	}{
		"sent":                   {registry(takes, wire.CapabilityInterrupt), runningSession(), http.StatusAccepted},
		"it has stopped":         {registry(takes, wire.CapabilityInterrupt), ended, http.StatusConflict},
		"an older agentrqd":      {registry(&interruptDaemon{}), runningSession(), http.StatusConflict},
		"not connected":          {registry(nil), runningSession(), http.StatusConflict},
		"no machine connections": {nil, runningSession(), http.StatusServiceUnavailable},
		"socket broken":          {registry(&brokenDaemonConn{}, wire.CapabilityInterrupt), runningSession(), http.StatusBadGateway},
	} {
		h := &handler{crud: &killCrud{session: tc.session}, machineRegistry: tc.reg}
		app := fiber.New()
		app.Use(func(c fiber.Ctx) error { signedin.Set(c, "user-1", "user-1"); return c.Next() })
		app.Post(_routePathSessionInterrupt, h.interruptSession())
		res, err := app.Test(httptest.NewRequest(http.MethodPost, "/sessions/"+monoflake.ID(500).String()+"/interrupt", nil))
		if err != nil || res.StatusCode != tc.want {
			t.Errorf("%s: status = %v, %v; want %d", name, res.StatusCode, err, tc.want)
		}
	}
	// A session that cannot be read, as another account's, is interrupted by nobody.
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error { signedin.Set(c, "user-1", "user-1"); return c.Next() })
	app.Post(_routePathSessionInterrupt, (&handler{crud: &killCrud{unread: entity.ErrNotFound}, machineRegistry: registry(takes, wire.CapabilityInterrupt)}).interruptSession())
	if res, err := app.Test(httptest.NewRequest(http.MethodPost, "/sessions/"+monoflake.ID(500).String()+"/interrupt", nil)); err != nil || res.StatusCode != http.StatusNotFound {
		t.Errorf("unread: status = %v, %v", res.StatusCode, err)
	}
	// Only the one that was sent.
	trail.one(map[string]any{"action": "machine.terminal.interrupt", "outcome": "success", "user_id": "user-1"})
	if len(takes.sent) != 1 {
		t.Fatalf("sent %d frames", len(takes.sent))
	}
	ctl, err := wire.ParseControl(takes.sent[0])
	if err != nil || ctl.Op != wire.OpInterruptSession || string(ctl.Body) != `{"sessionId":500}` {
		t.Errorf("sent %s %s, %v", ctl.Op, ctl.Body, err)
	}
}
