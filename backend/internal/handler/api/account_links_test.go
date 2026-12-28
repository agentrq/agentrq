// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	machinectrl "github.com/agentrq/agentrq/backend/internal/controller/machine"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
	"github.com/agentrq/agentrq/daemon/wire"
)

// A file read is let through without a name, never with another account's.
func TestAFileReadThatNamesAnAccountIsHeldToIt(t *testing.T) {
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		if !pageMayAsk(c, auth.Identity{PersonID: "p", Account: "b"}) {
			return c.SendStatus(fiber.StatusConflict)
		}
		return c.Next()
	})
	app.Get("/f", func(c fiber.Ctx) error { return c.SendStatus(fiber.StatusNoContent) }).Name("skill_file:read")
	for target, want := range map[string]int{
		"/f": http.StatusNoContent, "/f?pageAccount=b": http.StatusNoContent,
		"/f?pageAccount=a": http.StatusConflict, "/f?pageAccount=p": http.StatusConflict,
	} {
		res, err := app.Test(httptest.NewRequest(http.MethodGet, target, nil))
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != want {
			t.Errorf("%s: %d, want %d", target, res.StatusCode, want)
		}
	}
}

// No link to connect a Git account with is given on another's account.
func TestNoGitConnectLinkOnAnotherAccount(t *testing.T) {
	for _, tc := range []struct {
		account string
		want    bool
	}{{"p", true}, {"a", false}} {
		app := fiber.New()
		app.Use(func(c fiber.Ctx) error { signedin.Set(c, "p", tc.account); return c.Next() })
		h := &handler{}
		app.Get("/github", func(c fiber.Ctx) error { return c.JSON(fiber.Map{"url": h.ownLink(c, "u")}) })
		res, err := app.Test(httptest.NewRequest(http.MethodGet, "/github", nil))
		if err != nil {
			t.Fatal(err)
		}
		body := make([]byte, 100)
		n, _ := res.Body.Read(body)
		if got := string(body[:n]) == `{"url":"u"}`; got != tc.want {
			t.Errorf("on %s: %s", tc.account, body[:n])
		}
	}
}

// A machine is given nothing to keep from another's account: it is not asked.
// What it keeps can still be cleared there.
func TestNoProgramIsSavedOnAnotherAccount(t *testing.T) {
	reg := machinectrl.NewRegistry("pod-a")
	conn := &answeringConn{reg: reg, replyOp: wire.OpAcpGateway, body: wire.AcpGateway{}}
	reg.Add(11, conn)
	reg.SetCapabilities(11, conn, []string{wire.CapabilityAcpGateway, wire.CapabilityCustomAgents})
	h := &handler{crud: &customAgentsCrud{}, machineRegistry: reg, acpLookups: machinectrl.NewLookupCache(machinectrl.LookupCacheTTL)}
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error { signedin.Set(c, "p", "a"); return c.Next() })
	h.router = app
	h.registerMachineAcpGatewayRoutes()
	h.registerMachineCustomAgentRoutes()
	h.registerAgentSignInRoutes()

	machine := "/machines/" + monoflake.ID(11).String()
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPut, acpGatewayOf11, `{"program":"/x"}`},
		{http.MethodPut, machine + "/custom-agents/mine", `{"name":"n","command":["x"]}`},
		{http.MethodPut, machine + "/agent-sign-in/key", `{"agent":"claude","way":"apiKey","key":"k"}`},
		{http.MethodPost, "/workspaces/" + monoflake.ID(1).String() + "/agent/sign-in", `{}`},
	} {
		status, answer := callCustomAgents(t, app, tc.method, tc.path, tc.body)
		if status != http.StatusForbidden || answer != `{"error":"`+auth.ErrAccountHolderOnly.Error()+`"}` {
			t.Errorf("%s %s = %d %s, want it refused", tc.method, tc.path, status, answer)
		}
		if conn.got.Op != "" {
			t.Errorf("%s %s asked the machine %q", tc.method, tc.path, conn.got.Op)
		}
	}
	if status, answer := callCustomAgents(t, app, http.MethodPut, acpGatewayOf11, `{"program":""}`); status != http.StatusOK || conn.got.Op != wire.OpSetAcpGateway {
		t.Errorf("clearing = %d %s, asked %q", status, answer, conn.got.Op)
	}
}
