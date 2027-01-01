// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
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

// customAgentsCrud owns machines unless told otherwise and records the
// commands counted.
type customAgentsCrud struct {
	acpGatewayCrud
	recorded []crudentity.RecordMachineCommandRequest
}

func (c *customAgentsCrud) RecordMachineCommand(_ context.Context, req crudentity.RecordMachineCommandRequest) {
	c.recorded = append(c.recorded, req)
}

// customAgentsRig is a machine 11 connected with caps, answering with reply.
func customAgentsRig(t *testing.T, caps []string, reply wire.CustomAgentsList) (*fiber.App, *answeringConn, *customAgentsCrud, *machinectrl.LookupCache) {
	t.Helper()
	reg := machinectrl.NewRegistry("pod-a")
	conn := &answeringConn{reg: reg, replyOp: wire.OpCustomAgents, body: reply}
	reg.Add(11, conn)
	reg.SetCapabilities(11, conn, caps)
	c := &customAgentsCrud{}
	cache := machinectrl.NewLookupCache(machinectrl.LookupCacheTTL)
	return customAgentsApp(c, reg, cache), conn, c, cache
}

func customAgentsApp(c *customAgentsCrud, reg *machinectrl.Registry, cache *machinectrl.LookupCache) *fiber.App {
	h := &handler{crud: c, machineRegistry: reg, acpLookups: cache}
	app := fiber.New()
	app.Use(func(ctx fiber.Ctx) error {
		signedin.Set(ctx, "person", "user-1")
		return ctx.Next()
	})
	h.router = app
	h.registerMachineCustomAgentRoutes()
	return app
}

var customAgentsOf11 = "/machines/" + monoflake.ID(11).String() + "/custom-agents"

func callCustomAgents(t *testing.T, app *fiber.App, method, path, body string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func decodeCustomAgents(t *testing.T, body string) view.MachineCustomAgents {
	t.Helper()
	var out view.MachineCustomAgents
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	return out
}

var bubAgent = wire.CustomAgent{ID: "bub", Name: "Bub", Command: []string{"bub-acp-server", "--stdio"}}

func TestListMachineCustomAgents(t *testing.T) {
	app, conn, _, _ := customAgentsRig(t, []string{wire.CapabilityCustomAgents}, wire.CustomAgentsList{Agents: []wire.CustomAgent{bubAgent}})
	status, body := callCustomAgents(t, app, http.MethodGet, customAgentsOf11, "")
	if status != http.StatusOK {
		t.Fatalf("status = %d: %s", status, body)
	}
	got := decodeCustomAgents(t, body)
	want := view.MachineCustomAgents{Agents: []view.MachineCustomAgent{{ID: "bub", Name: "Bub", Command: []string{"bub-acp-server", "--stdio"}}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if conn.got.Op != wire.OpListCustomAgents {
		t.Errorf("asked %q", conn.got.Op)
	}
}

// A page can always render the answer: a machine that cannot be asked says
// why, with an empty list, rather than failing.
func TestListMachineCustomAgentsSaysWhyItCannot(t *testing.T) {
	outdated, _, _, _ := customAgentsRig(t, nil, wire.CustomAgentsList{})
	if _, body := callCustomAgents(t, outdated, http.MethodGet, customAgentsOf11, ""); body != `{"agents":[],"unavailable":"outdated"}` {
		t.Errorf("an old agentrqd answered %s", body)
	}

	offline := customAgentsApp(&customAgentsCrud{}, machinectrl.NewRegistry("pod-a"), nil)
	if _, body := callCustomAgents(t, offline, http.MethodGet, customAgentsOf11, ""); body != `{"agents":[],"unavailable":"offline"}` {
		t.Errorf("a machine not connected answered %s", body)
	}
	noRegistry := customAgentsApp(&customAgentsCrud{}, nil, nil)
	if _, body := callCustomAgents(t, noRegistry, http.MethodGet, customAgentsOf11, ""); body != `{"agents":[],"unavailable":"offline"}` {
		t.Errorf("a server with no registry answered %s", body)
	}

	// Connected, but the daemon never answers.
	reg := machinectrl.NewRegistry("pod-a")
	conn := &fakeConn{sendErr: io.ErrClosedPipe}
	reg.Add(11, conn)
	reg.SetCapabilities(11, conn, []string{wire.CapabilityCustomAgents})
	if _, body := callCustomAgents(t, customAgentsApp(&customAgentsCrud{}, reg, nil), http.MethodGet, customAgentsOf11, ""); body != `{"agents":[],"unavailable":"offline"}` {
		t.Errorf("a silent machine answered %s", body)
	}
}

func TestCustomAgentsAreOnlyTheOwners(t *testing.T) {
	reg := machinectrl.NewRegistry("pod-a")
	c := &customAgentsCrud{acpGatewayCrud: acpGatewayCrud{machineErr: base.ErrNotFound}}
	app := customAgentsApp(c, reg, nil)
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, customAgentsOf11, ""},
		{http.MethodPut, customAgentsOf11 + "/bub", `{"command":["x"]}`},
		{http.MethodPut, customAgentsOf11 + "/bub", `{`}, // 404 whatever the body
		{http.MethodDelete, customAgentsOf11 + "/bub", ""},
	} {
		if status, _ := callCustomAgents(t, app, tc.method, tc.path, tc.body); status != http.StatusNotFound {
			t.Errorf("%s %s = %d, want 404", tc.method, tc.path, status)
		}
	}
	if len(c.recorded) != 0 {
		t.Errorf("recorded %+v", c.recorded)
	}
}

func TestSaveMachineCustomAgent(t *testing.T) {
	app, conn, c, cache := customAgentsRig(t, []string{wire.CapabilityCustomAgents}, wire.CustomAgentsList{Agents: []wire.CustomAgent{bubAgent}})
	trail := captureAudit(t)
	defer func() {
		trail.one(map[string]any{"action": "machine.custom_agent.save", "user_id": "person", "account_id": "user-1", "machine_id": monoflake.ID(11).String(), "agent": "bub"})
	}()
	// Kept answers the change makes stale, and one it does not.
	keep := func(key machinectrl.LookupKey) {
		_, _ = cache.Load(context.Background(), key, func(context.Context) ([]byte, bool, error) { return []byte("old"), true, nil })
	}
	agents := machinectrl.LookupKey{MachineID: 11, Op: wire.OpListAcpAgents}
	bubModels := machinectrl.LookupKey{MachineID: 11, Op: wire.OpListAcpModels, Agent: "bub"}
	codexModels := machinectrl.LookupKey{MachineID: 11, Op: wire.OpListAcpModels, Agent: "codex-acp"}
	for _, key := range []machinectrl.LookupKey{agents, bubModels, codexModels} {
		keep(key)
	}

	status, body := callCustomAgents(t, app, http.MethodPut, customAgentsOf11+"/bub", `{"name":"Bub","command":["bub-acp-server","--stdio"]}`)
	if status != http.StatusOK || len(decodeCustomAgents(t, body).Agents) != 1 {
		t.Fatalf("status = %d: %s", status, body)
	}
	var sent wire.CustomAgent
	if err := json.Unmarshal(conn.got.Body, &sent); err != nil || conn.got.Op != wire.OpSaveCustomAgent || !reflect.DeepEqual(sent, bubAgent) {
		t.Errorf("sent %q %+v (%v)", conn.got.Op, sent, err)
	}
	if len(c.recorded) != 1 || c.recorded[0].Action != crudentity.ActionMachineCustomAgentSave || c.recorded[0].MachineID != 11 || c.recorded[0].UserID != "user-1" {
		t.Errorf("recorded %+v", c.recorded)
	}

	fresh := func(key machinectrl.LookupKey) bool {
		b, _ := cache.Load(context.Background(), key, func(context.Context) ([]byte, bool, error) { return []byte("new"), false, nil })
		return string(b) == "new"
	}
	if !fresh(agents) || !fresh(bubModels) || fresh(codexModels) {
		t.Error("the change forgot the wrong cached answers")
	}
}

func TestRemoveMachineCustomAgent(t *testing.T) {
	app, conn, c, _ := customAgentsRig(t, []string{wire.CapabilityCustomAgents}, wire.CustomAgentsList{Agents: []wire.CustomAgent{}})
	trail := captureAudit(t)
	defer func() {
		trail.one(map[string]any{"action": "machine.custom_agent.delete", "user_id": "person", "account_id": "user-1", "machine_id": monoflake.ID(11).String(), "agent": "bub"})
	}()
	status, body := callCustomAgents(t, app, http.MethodDelete, customAgentsOf11+"/bub", "")
	if status != http.StatusOK || body != `{"agents":[]}` {
		t.Fatalf("status = %d: %s", status, body)
	}
	if conn.got.Op != wire.OpRemoveCustomAgent || string(conn.got.Body) != `{"id":"bub"}` {
		t.Errorf("sent %q %s", conn.got.Op, conn.got.Body)
	}
	if len(c.recorded) != 1 || c.recorded[0].Action != crudentity.ActionMachineCustomAgentRemove {
		t.Errorf("recorded %+v", c.recorded)
	}
}

func TestChangingCustomAgentsIsRefused(t *testing.T) {
	refused, _, refusedCrud, _ := customAgentsRig(t, []string{wire.CapabilityCustomAgents},
		wire.CustomAgentsList{Agents: []wire.CustomAgent{}, Error: `program not found on this machine: "bub"`})
	outdated, _, _, _ := customAgentsRig(t, nil, wire.CustomAgentsList{})
	offline := customAgentsApp(&customAgentsCrud{}, machinectrl.NewRegistry("pod-a"), nil)
	silentReg := machinectrl.NewRegistry("pod-a")
	silentConn := &fakeConn{sendErr: io.ErrClosedPipe}
	silentReg.Add(11, silentConn)
	silentReg.SetCapabilities(11, silentConn, []string{wire.CapabilityCustomAgents})
	silent := customAgentsApp(&customAgentsCrud{}, silentReg, nil)

	for name, tc := range map[string]struct {
		app    *fiber.App
		body   string
		status int
		says   string
	}{
		"by the machine":     {refused, `{"command":["bub"]}`, http.StatusUnprocessableEntity, "program not found"},
		"an old agentrqd":    {outdated, `{"command":["bub"]}`, http.StatusConflict, "update agentrqd"},
		"offline":            {offline, `{"command":["bub"]}`, http.StatusConflict, "not connected"},
		"no answer":          {silent, `{"command":["bub"]}`, http.StatusGatewayTimeout, "did not answer"},
		"an unreadable body": {refused, `{"command":"bub"}`, http.StatusUnprocessableEntity, "invalid request payload"},
	} {
		t.Run(name, func(t *testing.T) {
			status, body := callCustomAgents(t, tc.app, http.MethodPut, customAgentsOf11+"/bub", tc.body)
			if status != tc.status || !strings.Contains(body, tc.says) {
				t.Errorf("= %d %s, want %d saying %q", status, body, tc.status, tc.says)
			}
		})
	}
	if len(refusedCrud.recorded) != 0 {
		t.Errorf("a refused change was counted: %+v", refusedCrud.recorded)
	}
}

// Agents the machine has but cannot run are said beside the ones it can.
func TestListMachineCustomAgentsSaysWhatWasLeftOut(t *testing.T) {
	app, _, _, _ := customAgentsRig(t, []string{wire.CapabilityCustomAgents},
		wire.CustomAgentsList{Agents: []wire.CustomAgent{bubAgent}, Error: "left out 1 agent(s) that cannot run"})
	_, body := callCustomAgents(t, app, http.MethodGet, customAgentsOf11, "")
	if got := decodeCustomAgents(t, body); got.Error != "left out 1 agent(s) that cannot run" || len(got.Agents) != 1 {
		t.Errorf("got %+v", got)
	}
}

// An answer that cannot be read is not a change made: nothing is forgotten,
// counted or reported as saved.
func TestAnUnreadableAnswerIsNotAChange(t *testing.T) {
	for name, tc := range map[string]struct {
		op   wire.Op
		body any
	}{
		"an error frame":         {wire.OpError, wire.CustomAgentsList{}},
		"another op":             {wire.OpAcpAgents, wire.CustomAgentsList{}},
		"a body that won't read": {wire.OpCustomAgents, "not a list"},
	} {
		t.Run(name, func(t *testing.T) {
			app, conn, c, cache := customAgentsRig(t, []string{wire.CapabilityCustomAgents}, wire.CustomAgentsList{})
			conn.replyOp, conn.body = tc.op, tc.body
			var n atomic.Int32
			key := machinectrl.LookupKey{MachineID: 11, Op: wire.OpListAcpAgents}
			_, _ = cache.Load(context.Background(), key, func(context.Context) ([]byte, bool, error) { n.Add(1); return []byte("a"), true, nil })

			for _, m := range []string{http.MethodPut, http.MethodDelete} {
				status, body := callCustomAgents(t, app, m, customAgentsOf11+"/bub", `{"command":["bub"]}`)
				if status != http.StatusBadGateway || !strings.Contains(body, "could not be read") {
					t.Errorf("%s = %d %s, want 502", m, status, body)
				}
			}
			if len(c.recorded) != 0 {
				t.Errorf("counted %+v", c.recorded)
			}
			_, _ = cache.Load(context.Background(), key, func(context.Context) ([]byte, bool, error) { n.Add(1); return []byte("a"), true, nil })
			if n.Load() != 1 {
				t.Error("an unread answer forgot the cached agent list")
			}
			if _, body := callCustomAgents(t, app, http.MethodGet, customAgentsOf11, ""); body != `{"agents":[],"unavailable":"offline"}` {
				t.Errorf("the list answered %s", body)
			}
		})
	}
}
