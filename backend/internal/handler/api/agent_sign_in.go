// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlaunch"
	machinectrl "github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	"github.com/agentrq/agentrq/daemon/wire"
)

const (
	_routePathAcpAuthMethods    = "/machines/:id/acp-auth-methods"
	_routePathAcpAgentKeys      = "/machines/:id/acp-agent-keys"
	_routePathAgentSignIn       = "/workspaces/:id/agent/sign-in"
	_routePathAgentSignInAnswer = "/workspaces/:id/agent/sign-in/answer"
)

var (
	_signInGone         = []byte(`{"error":{"message":"the agent is no longer waiting for this sign-in","code":410}}`)
	_machineUnreachable = []byte(`{"error":{"message":"could not reach that machine","code":502}}`)
)

func (h *handler) registerAgentSignInRoutes() {
	h.router.Get(_routePathAcpAuthMethods, h.listAcpAuthMethods())
	h.router.Post(_routePathAcpAgentKeys, h.saveAcpAgentKeys())
	h.router.Post(_routePathAgentSignIn, h.startAgentSignIn())
	h.router.Post(_routePathAgentSignInAnswer, h.answerAgentSignIn())
}

// listAcpAuthMethods answers how an agent signs in on a machine, and which of
// an API key sign-in's variables already hold a value there.
//
// A machine that is not the caller's, not connected or too old to say is
// refused with words to show. Past that it fails open like listAcpModels:
// Listed false is a machine that could not say, and only an answer is kept.
func (h *handler) listAcpAuthMethods() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		// Cloned: fiber reuses the request's buffer, and agent outlives the
		// request as a cache key and in a shared fetch.
		agent := strings.Clone(c.Query("agent"))
		if agent == "" {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		ctx, cancel := newContext(c)
		defer cancel()

		if _, err := h.crud.GetMachine(ctx, entity.GetMachineRequest{
			UserID: c.Locals("user_id").(string), MachineID: c.Params("id"),
		}); err != nil {
			return sendError(c, err)
		}
		machineID := monoflake.IDFromBase62(c.Params("id")).Int64()
		if err := h.launcher.SignInReady(machineID); err != nil {
			return sendError(c, err)
		}

		key := machinectrl.LookupKey{MachineID: machineID, Op: wire.OpListAcpAuthMethods, Agent: agent}
		body, err := h.acpLookups.Load(ctx, key, func(ctx context.Context) ([]byte, bool, error) {
			ask, _ := json.Marshal(wire.ListAcpAuthMethods{Agent: agent})
			list, err := askDaemonFor[wire.AcpAuthMethodsList](h, ctx, machineID, wire.Control{Op: key.Op, Body: ask})
			if err != nil {
				return nil, false, err
			}
			list.Agent = agent
			body, err := json.Marshal(list)
			return body, list.Listed, err
		})
		if err != nil {
			return c.JSON(wire.AcpAuthMethodsList{Agent: agent})
		}
		return c.Send(body)
	}
}

// saveAcpAgentKeys saves the API keys an agent's API key sign-in reads on a
// machine. They pass through: never stored or logged here. The machine takes
// only the variables the agent itself declares, and says why when it refuses.
func (h *handler) saveAcpAgentKeys() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		var rq view.SaveAcpAgentKeysRequest
		if err := c.Bind().Body(&rq); err != nil || rq.Agent == "" || rq.Method == "" || len(rq.Values) == 0 {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		values := make(map[string]string, len(rq.Values))
		for _, v := range rq.Values {
			values[v.Name] = v.Value
		}
		ctx, cancel := newContext(c)
		defer cancel()

		userID := c.Locals("user_id").(string)
		if _, err := h.crud.GetMachine(ctx, entity.GetMachineRequest{UserID: userID, MachineID: c.Params("id")}); err != nil {
			return sendError(c, err)
		}
		machineID := monoflake.IDFromBase62(c.Params("id")).Int64()
		if err := h.launcher.SignInReady(machineID); err != nil {
			return sendError(c, err)
		}

		body, _ := json.Marshal(wire.SetAcpAgentKeys{Agent: rq.Agent, Method: rq.Method, Values: values})
		reply, err := h.askDaemon(ctx, machineID, wire.Control{Op: wire.OpSetAcpAgentKeys, Body: body})
		if err != nil {
			c.Status(http.StatusBadGateway)
			return c.Send(_machineUnreachable)
		}
		if reply.Op == wire.OpError {
			var refusal struct {
				Error string `json:"error"`
			}
			if json.Unmarshal(reply.Body, &refusal) != nil || refusal.Error == "" {
				refusal.Error = "the machine did not save the keys"
			}
			return sendError(c, entity.NewLaunchError(entity.ErrLaunchInvalid, refusal.Error))
		}
		// The key changes what the machine answers for this agent: which
		// variables are set, and the models it can list once signed in.
		h.acpLookups.Forget(machinectrl.LookupKey{MachineID: machineID, Op: wire.OpListAcpAuthMethods, Agent: rq.Agent})
		h.acpLookups.Forget(machinectrl.LookupKey{MachineID: machineID, Op: wire.OpListAcpModels, Agent: rq.Agent})
		h.crud.RecordAgentSignIn(ctx, entity.RecordAgentSignInRequest{
			UserID:    userID,
			MachineID: c.Params("id"),
			KeySaved:  true,
		})
		return c.SendStatus(http.StatusNoContent)
	}
}

// startAgentSignIn runs one of an agent's sign-in methods in a terminal on a
// machine, through the launcher. 202 with the session, which the page opens.
func (h *handler) startAgentSignIn() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		var rq view.StartAgentSignInRequest
		if err := c.Bind().Body(&rq); err != nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		ctx, cancel := newContext(c)
		defer cancel()

		session, err := h.launcher.SignIn(ctx, agentlaunch.SignInRequest{
			UserID:          c.Locals("user_id").(string),
			WorkspaceID:     c.Params("id"),
			MachineID:       rq.MachineID,
			Agent:           rq.Agent,
			Method:          rq.Method,
			MethodType:      rq.MethodType,
			AllowUnverified: rq.AllowUnverified,
			Cols:            rq.Cols,
			Rows:            rq.Rows,
		})
		if err != nil {
			return sendError(c, err)
		}
		c.Status(http.StatusAccepted)
		return c.JSON(session)
	}
}

// answerAgentSignIn closes the sign-in card on a workspace: accept once the
// person signed in, cancel to give up. Only the sign-in the workspace shows
// is answered here; 410 when the agent no longer waits for it.
func (h *handler) answerAgentSignIn() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		var rq view.AnswerAgentSignInRequest
		if err := c.Bind().Body(&rq); err != nil || rq.RequestID == "" || (rq.Action != "accept" && rq.Action != "cancel") {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		workspaceID := monoflake.IDFromBase62(c.Params("id")).Int64()
		userID := c.Locals("user_id").(string)
		ctx, cancel := newContext(c)
		defer cancel()
		if ok, err := h.crud.CheckWorkspaceAccess(ctx, workspaceID, userID); err != nil || !ok {
			return c.Status(http.StatusForbidden).JSON(fiber.Map{"error": "forbidden"})
		}

		shown := h.mcpManager.AgentSignIn(workspaceID)
		srv := h.mcpManager.Get(workspaceID, userID)
		if shown == nil || shown.RequestID != rq.RequestID || srv == nil ||
			srv.RespondToElicitation(rq.RequestID, rq.Action, nil) != nil {
			c.Status(http.StatusGone)
			return c.Send(_signInGone)
		}
		return c.SendStatus(http.StatusNoContent)
	}
}
