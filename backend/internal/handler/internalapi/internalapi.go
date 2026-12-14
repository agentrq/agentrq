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
	"strings"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"

	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/clusterauth"
	"github.com/gofiber/fiber/v3"
)

// Prefix is where every internal route lives.
const Prefix = "/internal/v1"

// DeliverPath is where the proxy hands this instance a live event another
// instance forwarded for an account it owns.
const DeliverPath = Prefix + "/deliver"

// Params wires the internal routes.
type Params struct {
	// Router is the internal listener's own Fiber app, never the public one.
	Router     fiber.Router
	Auth       clusterauth.Service
	InstanceID string
	// OnRefuse, if set, is told the reason of every refused call.
	OnRefuse func(reason clusterauth.Reason)
	// Deliver, if set, serves DeliverPath: it sends a forwarded event to
	// this instance's subscribers, and never forwards it again.
	Deliver func(rq entity.ClusterDeliverRequest)
}

// Handler holds what the internal routes answer with.
type Handler struct {
	auth       clusterauth.Service
	instanceID string
	onRefuse   func(clusterauth.Reason)
	deliver    func(entity.ClusterDeliverRequest)
}

// New puts the verification in front of every route of p.Router, then the
// routes. Later slices add theirs to the group New returns.
func New(p Params) (*Handler, fiber.Router) {
	h := &Handler{auth: p.Auth, instanceID: p.InstanceID, onRefuse: p.OnRefuse, deliver: p.Deliver}
	if h.onRefuse == nil {
		h.onRefuse = func(clusterauth.Reason) {}
	}
	p.Router.Use(h.Verify)
	group := p.Router.Group(Prefix)
	group.Get("/ping", h.Ping)
	if h.deliver != nil {
		group.Post(strings.TrimPrefix(DeliverPath, Prefix), h.Deliver)
	}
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

// Deliver sends a forwarded event to the account's open pages here.
func (h *Handler) Deliver(c fiber.Ctx) error {
	rq := mapper.FromHTTPRequestToClusterDeliverRequestEntity(c)
	if rq == nil {
		return fiber.ErrBadRequest
	}
	h.deliver(*rq)
	return c.SendStatus(fiber.StatusNoContent)
}
