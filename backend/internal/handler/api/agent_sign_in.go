// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"net/http"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlaunch"
	machinectrl "github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
	"github.com/agentrq/agentrq/daemon/wire"
)

const (
	_routePathAgentSignIn    = "/machines/:id/agent-sign-in"
	_routePathAgentSignInKey = "/machines/:id/agent-sign-in/key"
	_routePathStartSignIn    = "/workspaces/:id/agent/sign-in"
)

// Signing an agent in on a machine from wherever the person is: the ways the
// machine offers, an API key kept there, and the agent's own login run there
// as a session whose output the page reads.
func (h *handler) registerAgentSignInRoutes() {
	h.router.Get(_routePathAgentSignIn, h.listAgentSignIn()).Name("machine_agent_sign_in:list")
	h.router.Put(_routePathAgentSignInKey, h.saveAgentKey()).Name("machine_agent_key:update")
	h.router.Post(_routePathStartSignIn, h.startAgentSignIn()).Name("workspace_agent_sign_in:create")
}

// listAgentSignIn answers how an agent can be signed in on a machine, or the
// sentence that says why it cannot be asked.
func (h *handler) listAgentSignIn() fiber.Handler {
	return func(c fiber.Ctx) error {
		ctx, cancel := newContext(c)
		defer cancel()
		out, err := h.launcher.SignInWays(ctx, agentlaunch.SignInWaysRequest{
			UserID:    signedin.AccountID(c),
			MachineID: c.Params("id"),
			Agent:     strings.Clone(c.Query("agent")),
		})
		return sendSignIn(c, out, err)
	}
}

// saveAgentKey keeps an API key for an agent on a machine, or removes it.
// The key passes through: never stored or logged here.
func (h *handler) saveAgentKey() fiber.Handler {
	return func(c fiber.Ctx) error {
		var payload view.SaveAgentKeyRequest
		if err := c.Bind().Body(&payload); err != nil {
			c.Set(_headerContentType, _mimeJSON)
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		// The machine keeps the key, and its agents run on it after they
		// leave. Removing one keeps nothing.
		if payload.Key != "" && onAnotherAccount(c) {
			return refuseNotHolder(c)
		}
		ctx, cancel := newContext(c)
		defer cancel()
		out, err := h.launcher.SaveAgentKey(ctx, agentlaunch.SaveAgentKeyRequest{
			UserID:    signedin.AccountID(c),
			MachineID: c.Params("id"),
			Agent:     payload.Agent,
			Way:       payload.Way,
			Key:       payload.Key,
		})
		if err == nil {
			// The agent now lists its models, or no longer does: ask again.
			h.acpLookups.Forget(machinectrl.LookupKey{
				MachineID: monoflake.IDFromBase62(c.Params("id")).Int64(), Op: wire.OpListAcpModels, Agent: payload.Agent,
			})
		}
		return sendSignIn(c, out, err)
	}
}

// startAgentSignIn runs a link way's login on a machine. 202 with the
// session, whose terminal the page follows.
func (h *handler) startAgentSignIn() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		// The machine stays signed in as whoever signed it in.
		if onAnotherAccount(c) {
			return refuseNotHolder(c)
		}
		var payload view.StartAgentSignInRequest
		if err := c.Bind().Body(&payload); err != nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		ctx, cancel := newContext(c)
		defer cancel()
		session, err := h.launcher.SignIn(ctx, agentlaunch.SignInRequest{
			UserID:          signedin.AccountID(c),
			WorkspaceID:     c.Params("id"),
			MachineID:       payload.MachineID,
			Agent:           payload.Agent,
			Way:             payload.Way,
			AllowUnverified: payload.AllowUnverified,
			Cols:            payload.Cols,
			Rows:            payload.Rows,
		})
		if err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		c.Status(http.StatusAccepted)
		return c.JSON(session)
	}
}

// sendSignIn answers the ways, or the sentence that refused them.
func sendSignIn(c fiber.Ctx, out *entity.AgentSignIn, err error) error {
	c.Set(_headerContentType, _mimeJSON)
	if err != nil {
		e, status := mapper.FromErrorToHTTPResponse(err)
		c.Status(status)
		return c.Send(e)
	}
	return c.Send(mapper.FromAgentSignInEntityToHTTPResponse(out))
}
