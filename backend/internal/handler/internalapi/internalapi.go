// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package internalapi serves /internal/v1/*, the calls agentrq-rp makes to
// this instance in cluster mode, on a listener of its own on a private
// address. Every call is verified before any route sees it.
package internalapi

import (
	"errors"
	"net/http"

	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/clusterauth"
	"github.com/gofiber/fiber/v3"
)

// Prefix is where every internal route lives.
const Prefix = "/internal/v1"

// Params wires the internal routes.
type Params struct {
	// Router is the internal listener's own Fiber app, never the public one.
	Router     fiber.Router
	Auth       clusterauth.Service
	InstanceID string
	// OnRefuse, if set, is told the reason of every refused call.
	OnRefuse func(reason clusterauth.Reason)
	// Connections counts the agent streams open here, by base62 user id.
	Connections func() map[string]int
}

// Handler holds what the internal routes answer with.
type Handler struct {
	auth        clusterauth.Service
	instanceID  string
	onRefuse    func(clusterauth.Reason)
	connections func() map[string]int
}

// New puts the verification in front of every route of p.Router, then the
// routes. Later slices add theirs to the group New returns.
func New(p Params) (*Handler, fiber.Router) {
	h := &Handler{auth: p.Auth, instanceID: p.InstanceID, onRefuse: p.OnRefuse, connections: p.Connections}
	if h.onRefuse == nil {
		h.onRefuse = func(clusterauth.Reason) {}
	}
	p.Router.Use(h.Verify)
	group := p.Router.Group(Prefix)
	group.Get("/ping", h.Ping)
	group.Get("/connections", h.Connections)
	return h, group
}

// Verify refuses a call that is not signed by the proxy, per protocol v1: an
// unknown protocol is a 400 that says so, anything else a 401 that says
// nothing.
func (h *Handler) Verify(c fiber.Ctx) error {
	header := http.Header{}
	for _, name := range []string{clusterauth.HeaderProtocol, clusterauth.HeaderFrom, clusterauth.HeaderAccount, clusterauth.HeaderTime, clusterauth.HeaderSignature} {
		if v := c.Get(name); v != "" {
			header.Set(name, v)
		}
	}
	err := h.auth.Verify(c.Context(), c.Method(), c.OriginalURL(), header, c.BodyRaw())
	if err == nil {
		return c.Next()
	}
	var refusal *clusterauth.Refusal
	if !errors.As(err, &refusal) {
		refusal = &clusterauth.Refusal{Status: fiber.StatusUnauthorized, Reason: clusterauth.ReasonSignature}
	}
	h.onRefuse(refusal.Reason)
	if refusal.Status == fiber.StatusBadRequest {
		c.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
		return c.Status(fiber.StatusBadRequest).Send(mapper.FromClusterErrorToHTTPResponse(clusterauth.ErrorProtocolUnsupported))
	}
	// No body: the status says all a caller is told.
	c.Status(fiber.StatusUnauthorized)
	return nil
}

// Ping answers which instance the proxy reached.
func (h *Handler) Ping(c fiber.Ctx) error {
	c.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
	return c.Send(mapper.FromClusterPingToHTTPResponse(h.instanceID, clusterauth.Protocol))
}

// Connections answers the agent streams open on this instance, by account,
// for the cluster proxy's fan-out to sum.
func (h *Handler) Connections(c fiber.Ctx) error {
	c.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
	return c.Send(mapper.FromClusterConnectionsToHTTPResponse(h.instanceID, h.connections()))
}
