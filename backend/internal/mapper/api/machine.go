// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"github.com/gofiber/fiber/v3"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	"github.com/agentrq/agentrq/daemon/wire"
)

// FromHTTPRequestToEnrolMachineRequestEntity reads an enrolment request.
//
// Returns nil for a body that cannot be parsed. Note what it does **not** do:
// read a user id. The caller is unauthenticated and the code decides whose
// machine this becomes — taking an account from the request would let anyone
// enrol a machine into anyone's account.
func FromHTTPRequestToEnrolMachineRequestEntity(c fiber.Ctx) *entity.EnrolMachineRequest {
	var payload struct {
		Code     string `json:"code"`
		Name     string `json:"name"`
		Hostname string `json:"hostname"`
		OS       string `json:"os"`
		Arch     string `json:"arch"`
		Version  string `json:"version"`
	}
	if err := c.Bind().Body(&payload); err != nil {
		return nil
	}
	return &entity.EnrolMachineRequest{
		Code:     payload.Code,
		Name:     payload.Name,
		Hostname: payload.Hostname,
		OS:       payload.OS,
		Arch:     payload.Arch,
		Version:  payload.Version,
	}
}

// FromCustomAgentWiresToMachineCustomAgentViews maps a machine's custom ACP
// agents, as it sent them, to the machine page's. Never nil, so the page
// gets a list.
func FromCustomAgentWiresToMachineCustomAgentViews(agents []wire.CustomAgent) []view.MachineCustomAgent {
	out := make([]view.MachineCustomAgent, 0, len(agents))
	for _, a := range agents {
		out = append(out, view.MachineCustomAgent{ID: a.ID, Name: a.Name, Command: a.Command})
	}
	return out
}

// FromAcpGatewayWireToMachineAcpGatewayView maps a machine's acp-gateway
// setting, as it sent it, to the machine page's.
func FromAcpGatewayWireToMachineAcpGatewayView(g wire.AcpGateway) view.MachineAcpGateway {
	return view.MachineAcpGateway{Program: g.Program, Default: g.Default, Error: g.Error}
}
