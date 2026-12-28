// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/audit"

	machinectrl "github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
	"github.com/agentrq/agentrq/daemon/wire"
)

const (
	_routePathMachineCustomAgents = "/machines/:id/custom-agents"
	_routePathMachineCustomAgent  = "/machines/:id/custom-agents/:agentId"

	// Why a machine's custom agents cannot be shown or changed now.
	_customAgentsOffline  = "offline"
	_customAgentsOutdated = "outdated"
)

// errCustomAgentsReply is a machine's answer this server cannot read as its
// custom agents: an error frame, another op, or a body that does not decode.
const errCustomAgentsReply err = "machine: unreadable custom agents reply"

// A machine's custom ACP agents live on the machine, in agentrqd's own file:
// these routes only relay the machine page to it, and store nothing. A launch
// names a custom agent by id, as it names a registry agent.
func (h *handler) registerMachineCustomAgentRoutes() {
	h.router.Get(_routePathMachineCustomAgents, h.listMachineCustomAgents()).Name("machine_custom_agent:list")
	h.router.Put(_routePathMachineCustomAgent, h.saveMachineCustomAgent()).Name("machine_custom_agent:update")
	h.router.Delete(_routePathMachineCustomAgent, h.removeMachineCustomAgent()).Name("machine_custom_agent:delete")
}

// listMachineCustomAgents answers the machine's custom agents, or why there
// are none to show: a page can always render it.
func (h *handler) listMachineCustomAgents() fiber.Handler {
	return func(c fiber.Ctx) error {
		machineID, ok := h.ownedMachine(c)
		if !ok {
			return nil
		}
		out := view.MachineCustomAgents{Agents: []view.MachineCustomAgent{}}
		if out.Unavailable = h.customAgentsUnavailable(machineID); out.Unavailable == "" {
			list, err := h.askCustomAgents(c, machineID, wire.Control{Op: wire.OpListCustomAgents})
			if err != nil {
				out.Unavailable = _customAgentsOffline
			} else {
				out.Agents = mapper.FromCustomAgentWiresToMachineCustomAgentViews(list.Agents)
				// Agents the machine has but cannot run, said beside the rest.
				out.Error = list.Error
			}
		}
		return c.JSON(out)
	}
}

// saveMachineCustomAgent adds a custom agent to the machine, or replaces the
// one with that id. The machine checks it, and that its program is there.
func (h *handler) saveMachineCustomAgent() fiber.Handler {
	return func(c fiber.Ctx) error {
		// The machine keeps the program, and runs it after they leave.
		if onAnotherAccount(c) {
			return refuseOtherAccount(c)
		}
		// A foreign machine is 404 whatever the body holds.
		machineID, ok := h.ownedMachine(c)
		if !ok {
			return nil
		}
		var payload view.SaveMachineCustomAgentRequest
		if err := c.Bind().Body(&payload); err != nil {
			c.Set(_headerContentType, _mimeJSON)
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		body, _ := json.Marshal(wire.CustomAgent{ID: c.Params("agentId"), Name: payload.Name, Command: payload.Command})
		return h.changeCustomAgents(c, machineID, wire.Control{Op: wire.OpSaveCustomAgent, Body: body}, entity.ActionMachineCustomAgentSave)
	}
}

// removeMachineCustomAgent removes a custom agent from the machine.
func (h *handler) removeMachineCustomAgent() fiber.Handler {
	return func(c fiber.Ctx) error {
		machineID, ok := h.ownedMachine(c)
		if !ok {
			return nil
		}
		body, _ := json.Marshal(wire.RemoveCustomAgent{ID: c.Params("agentId")})
		return h.changeCustomAgents(c, machineID, wire.Control{Op: wire.OpRemoveCustomAgent, Body: body}, entity.ActionMachineCustomAgentRemove)
	}
}

// changeCustomAgents sends a save or remove to the machine and answers its
// list as it now stands, or the machine's reason for refusing.
func (h *handler) changeCustomAgents(c fiber.Ctx, machineID int64, ask wire.Control, action entity.Action) error {
	refuse := func(status int, message string) error {
		c.Set(_headerContentType, _mimeJSON)
		c.Status(status)
		return c.Send(mapper.FromMessageToHTTPResponse(message, status))
	}
	switch h.customAgentsUnavailable(machineID) {
	case _customAgentsOffline:
		return refuse(http.StatusConflict, "that machine is not connected")
	case _customAgentsOutdated:
		return refuse(http.StatusConflict, "update agentrqd on this machine to add custom agents from here")
	}
	list, err := h.askCustomAgents(c, machineID, ask)
	if errors.Is(err, errCustomAgentsReply) {
		// Not known to have changed: nothing is forgotten, audited or counted.
		return refuse(http.StatusBadGateway, "that machine's answer could not be read")
	}
	if err != nil {
		return refuse(http.StatusGatewayTimeout, "that machine did not answer")
	}
	if list.Error != "" {
		return refuse(http.StatusUnprocessableEntity, list.Error)
	}

	// The machine's agent list, and the models of the agent changed, now
	// answer differently: ask again rather than wait out the cache.
	agentID := strings.Clone(c.Params("agentId"))
	h.acpLookups.Forget(
		machinectrl.LookupKey{MachineID: machineID, Op: wire.OpListAcpAgents},
		machinectrl.LookupKey{MachineID: machineID, Op: wire.OpListAcpModels, Agent: agentID},
	)
	userID := signedin.AccountID(c)
	// Audited: the agent is a program this machine will run.
	audited, msg := audit.MachineCustomAgentSave, "custom ACP agent saved"
	if action == entity.ActionMachineCustomAgentRemove {
		audited, msg = audit.MachineCustomAgentDelete, "custom ACP agent deleted"
	}
	auditOK(c, audited).Str("machine_id", monoflake.ID(machineID).String()).Str("agent", agentID).Msg(msg)
	ctx, cancel := newContext(c)
	defer cancel()
	h.crud.RecordMachineCommand(ctx, entity.RecordMachineCommandRequest{UserID: userID, MachineID: machineID, Action: action})

	return c.JSON(view.MachineCustomAgents{Agents: mapper.FromCustomAgentWiresToMachineCustomAgentViews(list.Agents)})
}

// ownedMachine is the route's machine, when it is the caller's; otherwise it
// has answered the request.
func (h *handler) ownedMachine(c fiber.Ctx) (int64, bool) {
	ctx, cancel := newContext(c)
	defer cancel()
	if _, err := h.crud.GetMachine(ctx, entity.GetMachineRequest{
		UserID: signedin.AccountID(c), MachineID: c.Params("id"),
	}); err != nil {
		e, status := mapper.FromErrorToHTTPResponse(err)
		c.Set(_headerContentType, _mimeJSON)
		c.Status(status)
		_ = c.Send(e)
		return 0, false
	}
	return monoflake.IDFromBase62(c.Params("id")).Int64(), true
}

// customAgentsUnavailable says why the machine cannot be asked about its
// custom agents, or nothing when it can.
func (h *handler) customAgentsUnavailable(machineID int64) string {
	if h.machineRegistry == nil {
		return _customAgentsOffline
	}
	if _, err := h.machineRegistry.Get(machineID); err != nil {
		return _customAgentsOffline
	}
	if !h.machineRegistry.HasCapability(machineID, wire.CapabilityCustomAgents) {
		return _customAgentsOutdated
	}
	return ""
}

// askCustomAgents asks the machine and reads its list. Unlike the launch
// form's lookups it does not fail open: a change that comes back unread must
// not be reported as made.
func (h *handler) askCustomAgents(c fiber.Ctx, machineID int64, ask wire.Control) (wire.CustomAgentsList, error) {
	ctx, cancel := newContext(c)
	defer cancel()
	var list wire.CustomAgentsList
	reply, err := h.askDaemon(ctx, machineID, ask)
	if err != nil {
		return list, err
	}
	if reply.Op != wire.OpCustomAgents || json.Unmarshal(reply.Body, &list) != nil {
		return wire.CustomAgentsList{}, errCustomAgentsReply
	}
	return list, nil
}
