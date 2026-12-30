// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	machinectrl "github.com/agentrq/agentrq/backend/internal/controller/machine"
	crudentity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
	"github.com/agentrq/agentrq/daemon/wire"
)

// gatewaySettingRig is a machine 11 connected with caps, answering with reply.
func gatewaySettingRig(t *testing.T, caps []string, reply any) (*fiber.App, *answeringConn, *customAgentsCrud, *machinectrl.LookupCache) {
	t.Helper()
	reg := machinectrl.NewRegistry("pod-a")
	conn := &answeringConn{reg: reg, replyOp: wire.OpAcpGateway, body: reply}
	reg.Add(11, conn)
	reg.SetCapabilities(11, conn, caps)
	c := &customAgentsCrud{}
	cache := machinectrl.NewLookupCache(machinectrl.LookupCacheTTL)
	return gatewaySettingApp(c, reg, cache), conn, c, cache
}

func gatewaySettingApp(c *customAgentsCrud, reg *machinectrl.Registry, cache *machinectrl.LookupCache) *fiber.App {
	h := &handler{crud: c, machineRegistry: reg, acpLookups: cache}
	app := fiber.New()
	app.Use(func(ctx fiber.Ctx) error {
		signedin.Set(ctx, "person", "user-1")
		return ctx.Next()
	})
	h.router = app
	h.registerMachineAcpGatewayRoutes()
	return app
}

var acpGatewayOf11 = "/machines/" + monoflake.ID(11).String() + "/acp-gateway"

func decodeGatewaySetting(t *testing.T, body string) view.MachineAcpGateway {
	t.Helper()
	var out view.MachineAcpGateway
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	return out
}

func TestGetMachineAcpGateway(t *testing.T) {
	app, conn, _, _ := gatewaySettingRig(t, []string{wire.CapabilityAcpGateway},
		wire.AcpGateway{Program: "/opt/gw/acp-gateway", Default: "/usr/bin/acp-gateway", Error: "left out"})
	status, body := callCustomAgents(t, app, http.MethodGet, acpGatewayOf11, "")
	if status != http.StatusOK {
		t.Fatalf("status = %d: %s", status, body)
	}
	want := view.MachineAcpGateway{Program: "/opt/gw/acp-gateway", Default: "/usr/bin/acp-gateway", Error: "left out"}
	if got := decodeGatewaySetting(t, body); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if conn.got.Op != wire.OpGetAcpGateway {
		t.Errorf("asked %q", conn.got.Op)
	}
}

// A page can always render the answer: a machine that cannot be asked says
// why rather than failing.
func TestGetMachineAcpGatewaySaysWhyItCannot(t *testing.T) {
	outdated, _, _, _ := gatewaySettingRig(t, []string{wire.CapabilityCustomAgents}, wire.AcpGateway{})
	if _, body := callCustomAgents(t, outdated, http.MethodGet, acpGatewayOf11, ""); body != `{"program":"","default":"","unavailable":"outdated"}` {
		t.Errorf("an old agentrqd answered %s", body)
	}
	offline := gatewaySettingApp(&customAgentsCrud{}, machinectrl.NewRegistry("pod-a"), nil)
	if _, body := callCustomAgents(t, offline, http.MethodGet, acpGatewayOf11, ""); body != `{"program":"","default":"","unavailable":"offline"}` {
		t.Errorf("a machine not connected answered %s", body)
	}
	noRegistry := gatewaySettingApp(&customAgentsCrud{}, nil, nil)
	if _, body := callCustomAgents(t, noRegistry, http.MethodGet, acpGatewayOf11, ""); body != `{"program":"","default":"","unavailable":"offline"}` {
		t.Errorf("a server with no registry answered %s", body)
	}
	reg := machinectrl.NewRegistry("pod-a")
	conn := &fakeConn{sendErr: io.ErrClosedPipe}
	reg.Add(11, conn)
	reg.SetCapabilities(11, conn, []string{wire.CapabilityAcpGateway})
	if _, body := callCustomAgents(t, gatewaySettingApp(&customAgentsCrud{}, reg, nil), http.MethodGet, acpGatewayOf11, ""); body != `{"program":"","default":"","unavailable":"offline"}` {
		t.Errorf("a silent machine answered %s", body)
	}
}

func TestAcpGatewayIsOnlyTheOwners(t *testing.T) {
	c := &customAgentsCrud{acpGatewayCrud: acpGatewayCrud{machineErr: base.ErrNotFound}}
	app := gatewaySettingApp(c, machinectrl.NewRegistry("pod-a"), nil)
	for _, tc := range []struct{ method, body string }{
		{http.MethodGet, ""},
		{http.MethodPut, `{"program":"/x"}`},
		{http.MethodPut, `{`}, // 404 whatever the body
	} {
		if status, _ := callCustomAgents(t, app, tc.method, acpGatewayOf11, tc.body); status != http.StatusNotFound {
			t.Errorf("%s %q = %d, want 404", tc.method, tc.body, status)
		}
	}
	if len(c.recorded) != 0 {
		t.Errorf("recorded %+v", c.recorded)
	}
}

// A set is relayed, counted, and forgets every lookup the machine answered
// with the program it ran before, and only that machine's.
func TestSetMachineAcpGateway(t *testing.T) {
	app, conn, c, cache := gatewaySettingRig(t, []string{wire.CapabilityAcpGateway}, wire.AcpGateway{Program: "/opt/gw/acp-gateway"})
	keep := func(key machinectrl.LookupKey) {
		_, _ = cache.Load(context.Background(), key, func(context.Context) ([]byte, bool, error) { return []byte("old"), true, nil })
	}
	agents := machinectrl.LookupKey{MachineID: 11, Op: wire.OpListAcpAgents}
	models := machinectrl.LookupKey{MachineID: 11, Op: wire.OpListAcpModels, Agent: "codex-acp"}
	other := machinectrl.LookupKey{MachineID: 12, Op: wire.OpListAcpAgents}
	for _, key := range []machinectrl.LookupKey{agents, models, other} {
		keep(key)
	}

	status, body := callCustomAgents(t, app, http.MethodPut, acpGatewayOf11, `{"program":"/opt/gw/acp-gateway"}`)
	if status != http.StatusOK || decodeGatewaySetting(t, body).Program != "/opt/gw/acp-gateway" {
		t.Fatalf("status = %d: %s", status, body)
	}
	if conn.got.Op != wire.OpSetAcpGateway || string(conn.got.Body) != `{"program":"/opt/gw/acp-gateway"}` {
		t.Errorf("sent %q %s", conn.got.Op, conn.got.Body)
	}
	if len(c.recorded) != 1 || c.recorded[0].Action != crudentity.ActionMachineAcpGatewaySet || c.recorded[0].MachineID != 11 || c.recorded[0].UserID != "user-1" {
		t.Errorf("recorded %+v", c.recorded)
	}
	fresh := func(key machinectrl.LookupKey) bool {
		b, _ := cache.Load(context.Background(), key, func(context.Context) ([]byte, bool, error) { return []byte("new"), false, nil })
		return string(b) == "new"
	}
	if !fresh(agents) || !fresh(models) || fresh(other) {
		t.Error("the change forgot the wrong cached answers")
	}
}

func TestSettingAcpGatewayIsRefused(t *testing.T) {
	refused, _, refusedCrud, _ := gatewaySettingRig(t, []string{wire.CapabilityAcpGateway},
		wire.AcpGateway{Error: "give the program's full path"})
	outdated, _, _, _ := gatewaySettingRig(t, nil, wire.AcpGateway{})
	offline := gatewaySettingApp(&customAgentsCrud{}, machinectrl.NewRegistry("pod-a"), nil)
	silentReg := machinectrl.NewRegistry("pod-a")
	silentConn := &fakeConn{sendErr: io.ErrClosedPipe}
	silentReg.Add(11, silentConn)
	silentReg.SetCapabilities(11, silentConn, []string{wire.CapabilityAcpGateway})
	silent := gatewaySettingApp(&customAgentsCrud{}, silentReg, nil)

	for name, tc := range map[string]struct {
		app    *fiber.App
		body   string
		status int
		says   string
	}{
		"by the machine":     {refused, `{"program":"gw"}`, http.StatusUnprocessableEntity, "full path"},
		"an old agentrqd":    {outdated, `{"program":"/gw"}`, http.StatusConflict, "update agentrqd"},
		"offline":            {offline, `{"program":"/gw"}`, http.StatusConflict, "not connected"},
		"no answer":          {silent, `{"program":"/gw"}`, http.StatusGatewayTimeout, "did not answer"},
		"an unreadable body": {refused, `{"program":1}`, http.StatusUnprocessableEntity, "invalid request payload"},
	} {
		t.Run(name, func(t *testing.T) {
			status, body := callCustomAgents(t, tc.app, http.MethodPut, acpGatewayOf11, tc.body)
			if status != tc.status || !strings.Contains(body, tc.says) {
				t.Errorf("= %d %s, want %d saying %q", status, body, tc.status, tc.says)
			}
		})
	}
	if len(refusedCrud.recorded) != 0 {
		t.Errorf("a refused change was counted: %+v", refusedCrud.recorded)
	}
}

// An answer that cannot be read is not a change made: nothing is forgotten,
// counted or reported as set.
func TestAnUnreadableGatewayAnswerIsNotAChange(t *testing.T) {
	for name, tc := range map[string]struct {
		op   wire.Op
		body any
	}{
		"an error frame":         {wire.OpError, wire.AcpGateway{}},
		"another op":             {wire.OpCustomAgents, wire.AcpGateway{}},
		"a body that won't read": {wire.OpAcpGateway, "not a setting"},
	} {
		t.Run(name, func(t *testing.T) {
			app, conn, c, cache := gatewaySettingRig(t, []string{wire.CapabilityAcpGateway}, wire.AcpGateway{})
			conn.replyOp, conn.body = tc.op, tc.body
			var n atomic.Int32
			key := machinectrl.LookupKey{MachineID: 11, Op: wire.OpListAcpAgents}
			_, _ = cache.Load(context.Background(), key, func(context.Context) ([]byte, bool, error) { n.Add(1); return []byte("a"), true, nil })

			status, body := callCustomAgents(t, app, http.MethodPut, acpGatewayOf11, `{"program":"/gw"}`)
			if status != http.StatusBadGateway || !strings.Contains(body, "could not be read") {
				t.Errorf("= %d %s, want 502", status, body)
			}
			if len(c.recorded) != 0 {
				t.Errorf("counted %+v", c.recorded)
			}
			_, _ = cache.Load(context.Background(), key, func(context.Context) ([]byte, bool, error) { n.Add(1); return []byte("a"), true, nil })
			if n.Load() != 1 {
				t.Error("an unread answer forgot the cached agent list")
			}
			if _, body := callCustomAgents(t, app, http.MethodGet, acpGatewayOf11, ""); body != `{"program":"","default":"","unavailable":"offline"}` {
				t.Errorf("the read answered %s", body)
			}
		})
	}
}
