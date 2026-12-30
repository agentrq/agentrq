// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"net/http"

	"github.com/gofiber/fiber/v3"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
)

// ReasonMaintenance is the reason of every 503 of maintenance mode, by which
// a client tells it from the server's other ones.
const ReasonMaintenance = "maintenance"

// FromMaintenanceEntityToRefusal is a request refused in maintenance mode, in
// the API's error shape.
func FromMaintenanceEntityToRefusal(m entity.Maintenance, message string) []byte {
	e := httpError{}
	e.Error.Code, e.Error.Message, e.Error.Reason = http.StatusServiceUnavailable, message, ReasonMaintenance
	b, _ := json.Marshal(struct {
		httpError
		Maintenance view.MaintenanceNotice `json:"maintenance"`
	}{e, notice(m)})
	return b
}

// FromMaintenanceEntityToRPCError is the same in JSON-RPC's, to the message
// of an agent's with id, or null.
func FromMaintenanceEntityToRPCError(m entity.Maintenance, id json.RawMessage, code int, message string) []byte {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	type rpcError struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Reason      string                 `json:"reason"`
			Maintenance view.MaintenanceNotice `json:"maintenance"`
		} `json:"data"`
	}
	e := rpcError{Code: code, Message: message}
	e.Data.Reason, e.Data.Maintenance = ReasonMaintenance, notice(m)
	b, _ := json.Marshal(struct {
		Version string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Error   rpcError        `json:"error"`
	}{"2.0", id, e})
	return b
}

func notice(m entity.Maintenance) view.MaintenanceNotice {
	if !m.Active() {
		return view.MaintenanceNotice{}
	}
	return view.MaintenanceNotice{Active: true, Message: m.Message, EndsAt: m.EndsAt}
}

// FromMaintenanceEntityToHTTPResponse is what anybody is told of it.
func FromMaintenanceEntityToHTTPResponse(m entity.Maintenance) []byte {
	b, _ := json.Marshal(notice(m))
	return b
}

// FromMaintenanceStatusEntityToHTTPResponse is what an admin is.
func FromMaintenanceStatusEntityToHTTPResponse(s entity.MaintenanceStatus) []byte {
	out := view.MaintenanceStatus{
		Phase: s.Phase, Message: s.Message, EndsAt: s.EndsAt, StartedAt: s.StartedAt, OnAt: s.OnAt,
		Quiet: s.Quiet, Unguarded: append([]string{}, s.Unguarded...), WaitingFor: s.WaitingFor, Problem: s.Problem,
		Servers: make([]view.MaintenanceServer, len(s.Servers)), OpenTables: append([]string{}, s.Open...),
	}
	for i, srv := range s.Servers {
		out.Servers[i] = view.MaintenanceServer{Name: srv.Name, Drained: srv.Drained}
	}
	b, _ := json.Marshal(out)
	return b
}

// FromHTTPRequestToMaintenanceRequestEntity is nil for a body that is none.
func FromHTTPRequestToMaintenanceRequestEntity(c fiber.Ctx) *entity.MaintenanceRequest {
	var rq view.MaintenanceChange
	if json.Unmarshal(c.BodyRaw(), &rq) != nil {
		return nil
	}
	return &entity.MaintenanceRequest{Message: rq.Message, EndsAt: rq.EndsAt}
}
