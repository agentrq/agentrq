// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/audit"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
	"github.com/agentrq/agentrq/daemon/wire"
)

const _routePathMachineAcpGateway = "/machines/:id/acp-gateway"

// errAcpGatewayReply is a machine's answer this server cannot read as its
// acp-gateway setting: an error frame, another op, or a body that does not
// decode.
const errAcpGatewayReply err = "machine: unreadable acp-gateway reply"

// The acp-gateway program an account runs on a machine lives on the machine,
// in agentrqd's own file, as custom agents do: these routes only relay the
// machine page to it, and store nothing.
func (h *handler) registerMachineAcpGatewayRoutes() {
	h.router.Get(_routePathMachineAcpGateway, h.getMachineAcpGateway()).Name("machine_acp_gateway:read")
	h.router.Put(_routePathMachineAcpGateway, h.setMachineAcpGateway()).Name("machine_acp_gateway:update")
}

// getMachineAcpGateway answers the machine's setting, or why there is none to
// show: a page can always render it.
func (h *handler) getMachineAcpGateway() fiber.Handler {
	return func(c fiber.Ctx) error {
		machineID, ok := h.ownedMachine(c)
		if !ok {
			return nil
		}
		var out view.MachineAcpGateway
		if out.Unavailable = h.acpGatewayUnavailable(machineID); out.Unavailable == "" {
			got, err := h.askAcpGateway(c, machineID, wire.Control{Op: wire.OpGetAcpGateway})
			if err != nil {
				out.Unavailable = _customAgentsOffline
			} else {
				out = mapper.FromAcpGatewayWireToMachineAcpGatewayView(got)
			}
		}
		return c.JSON(out)
	}
}

// setMachineAcpGateway names the acp-gateway the machine runs for this
// account, or clears it. The machine checks the program is there.
func (h *handler) setMachineAcpGateway() fiber.Handler {
	return func(c fiber.Ctx) error {
		// A foreign machine is 404 whatever the body holds.
		machineID, ok := h.ownedMachine(c)
		if !ok {
			return nil
		}
		refuse := func(status int, message string) error {
			c.Set(_headerContentType, _mimeJSON)
			c.Status(status)
			return c.Send(mapper.FromMessageToHTTPResponse(message, status))
		}
		var payload view.SetMachineAcpGatewayRequest
		if err := c.Bind().Body(&payload); err != nil {
			c.Set(_headerContentType, _mimeJSON)
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		// The machine keeps the program, and runs it after they leave.
		// Clearing it keeps nothing.
		if payload.Program != "" && onAnotherAccount(c) {
			return refuseOtherAccount(c)
		}
		switch h.acpGatewayUnavailable(machineID) {
		case _customAgentsOffline:
			return refuse(http.StatusConflict, "that machine is not connected")
		case _customAgentsOutdated:
			return refuse(http.StatusConflict, "update agentrqd on this machine to set its acp-gateway from here")
		}
		body, _ := json.Marshal(wire.SetAcpGateway{Program: payload.Program})
		got, err := h.askAcpGateway(c, machineID, wire.Control{Op: wire.OpSetAcpGateway, Body: body})
		if errors.Is(err, errAcpGatewayReply) {
			// Not known to have changed: nothing is forgotten, audited or counted.
			return refuse(http.StatusBadGateway, "that machine's answer could not be read")
		}
		if err != nil {
			return refuse(http.StatusGatewayTimeout, "that machine did not answer")
		}
		if got.Error != "" {
			return refuse(http.StatusUnprocessableEntity, got.Error)
		}

		// Every agent list and model list the machine gave came from the
		// program it ran before: ask again rather than wait out the cache.
		h.acpLookups.ForgetMachine(machineID)
		userID := signedin.AccountID(c)
		// Audited: the program is one this machine will run.
		auditOK(c, audit.MachineACPGatewayUpdate).Str("machine_id", monoflake.ID(machineID).String()).Str("program", got.Program).
			Msg("acp-gateway program changed")
		ctx, cancel := newContext(c)
		defer cancel()
		h.crud.RecordMachineCommand(ctx, entity.RecordMachineCommandRequest{UserID: userID, MachineID: machineID, Action: entity.ActionMachineAcpGatewaySet})

		return c.JSON(mapper.FromAcpGatewayWireToMachineAcpGatewayView(got))
	}
}

// acpGatewayUnavailable says why the machine cannot be asked about its
// acp-gateway, or nothing when it can.
func (h *handler) acpGatewayUnavailable(machineID int64) string {
	if h.machineRegistry == nil {
		return _customAgentsOffline
	}
	if _, err := h.machineRegistry.Get(machineID); err != nil {
		return _customAgentsOffline
	}
	if !h.machineRegistry.HasCapability(machineID, wire.CapabilityAcpGateway) {
		return _customAgentsOutdated
	}
	return ""
}

// askAcpGateway asks the machine and reads its setting. It does not fail
// open: a change that comes back unread must not be reported as made.
func (h *handler) askAcpGateway(c fiber.Ctx, machineID int64, ask wire.Control) (wire.AcpGateway, error) {
	ctx, cancel := newContext(c)
	defer cancel()
	var got wire.AcpGateway
	reply, err := h.askDaemon(ctx, machineID, ask)
	if err != nil {
		return got, err
	}
	if reply.Op != wire.OpAcpGateway || json.Unmarshal(reply.Body, &got) != nil {
		return wire.AcpGateway{}, errAcpGatewayReply
	}
	return got, nil
}
