// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package internalapi serves /internal/v1/*, the calls the cluster proxy makes to
// this instance in cluster mode, on a listener of its own on a private
// address. Every call is verified before any route sees it.
package internalapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/agentrq/agentrq/backend/internal/controller/ownedaccounts"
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

// The refusals of a release or a deliver that say why: the path or body
// names no account, or another one than the signed X-AgentRQ-Account; or a
// deliver's body is not a workspace id and a JSON object event.
const (
	ErrorAccountInvalid  = "cluster_account_invalid"
	ErrorAccountMismatch = "cluster_account_mismatch"
	ErrorEventInvalid    = "cluster_event_invalid"
	// ErrorFenced refuses owner-only work while this instance is out of the
	// cluster's live list.
	ErrorFenced = "cluster_fenced"
	// ErrorMembersUnavailable says the live list could not be read.
	ErrorMembersUnavailable = "cluster_members_unavailable"
)

// MembersPath is where the cluster proxy reads the live list of instances,
// from any of them.
const MembersPath = Prefix + "/members"

// MembersFunc reads the live list from the database, its clock included.
type MembersFunc func(ctx context.Context) (entity.ClusterMembers, error)

// ReleaseFunc lets go of an account that moved elsewhere, and says
// how many native ACP links and MCP workspace servers it ended.
type ReleaseFunc func(ctx context.Context, account int64) (acpLinks, mcpServers int)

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
	// Release serves POST /internal/v1/accounts/{id}/release.
	Release ReleaseFunc
	// Connections counts the agent streams open here, by base62 user id.
	Connections func() map[string]int
	// Fenced, if set, reports whether this instance is fenced: out of the
	// list in force. Then every route but ping, connections, members and
	// release answers 503, as all the others are owner-only work.
	Fenced func() bool
}

// Handler holds what the internal routes answer with.
type Handler struct {
	auth        clusterauth.Service
	instanceID  string
	onRefuse    func(clusterauth.Reason)
	deliver     func(entity.ClusterDeliverRequest)
	release     ReleaseFunc
	connections func() map[string]int
	fenced      func() bool
}

// New puts the verification in front of every route of p.Router, then the
// routes. Other routes are added to the group New returns.
func New(p Params) (*Handler, fiber.Router) {
	h := &Handler{auth: p.Auth, instanceID: p.InstanceID, onRefuse: p.OnRefuse, deliver: p.Deliver, release: p.Release, connections: p.Connections, fenced: p.Fenced}
	if h.onRefuse == nil {
		h.onRefuse = func(clusterauth.Reason) {}
	}
	p.Router.Use(h.Verify)
	if h.fenced != nil {
		p.Router.Use(h.OwnerOnly)
	}
	group := p.Router.Group(Prefix)
	group.Get("/ping", h.Ping)
	group.Get("/connections", h.Connections)
	if h.deliver != nil {
		group.Post(strings.TrimPrefix(DeliverPath, Prefix), h.Deliver)
	}
	group.Post("/accounts/:id/release", h.Release)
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

// OwnerOnly refuses, while this instance is fenced, every call that does an
// account owner's work: all but ping, connections, members and release,
// which a fenced instance still answers.
func (h *Handler) OwnerOnly(c fiber.Ctx) error {
	path := c.Path()
	open := path == Prefix+"/ping" || path == Prefix+"/connections" || path == MembersPath || strings.HasPrefix(path, Prefix+"/accounts/")
	if open || !h.fenced() {
		return c.Next()
	}
	c.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
	return c.Status(fiber.StatusServiceUnavailable).Send(mapper.FromClusterErrorToHTTPResponse(ErrorFenced))
}

// Members serves MembersPath on routes: the live list of instances, as
// the database holds it, read by members.
func Members(routes fiber.Router, members MembersFunc) {
	routes.Get(strings.TrimPrefix(MembersPath, Prefix), func(c fiber.Ctx) error {
		c.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
		m, err := members(c.Context())
		if err != nil {
			return c.Status(fiber.StatusServiceUnavailable).Send(mapper.FromClusterErrorToHTTPResponse(ErrorMembersUnavailable))
		}
		return c.Send(mapper.FromClusterMembersToHTTPResponse(m))
	})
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

// Deliver sends a forwarded event to the account's open pages here. The
// body's account must be the one the signed X-AgentRQ-Account names.
func (h *Handler) Deliver(c fiber.Ctx) error {
	rq := mapper.FromHTTPRequestToClusterDeliverRequestEntity(c)
	if rq == nil {
		c.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
		return c.Status(fiber.StatusBadRequest).Send(mapper.FromClusterErrorToHTTPResponse(ErrorEventInvalid))
	}
	if c.Get(clusterauth.HeaderAccount) != strconv.FormatInt(rq.Account, 10) {
		c.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
		return c.Status(fiber.StatusBadRequest).Send(mapper.FromClusterErrorToHTTPResponse(ErrorAccountMismatch))
	}
	h.deliver(*rq)
	return c.SendStatus(fiber.StatusNoContent)
}

// Release lets go of the account the path names, which must be the one the
// signed X-AgentRQ-Account names. Idempotent: an account holding nothing
// here is released too, with nothing ended.
func (h *Handler) Release(c fiber.Ctx) error {
	c.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
	account, ok := ownedaccounts.ParseAccount(c.Params("id"))
	if !ok {
		return c.Status(fiber.StatusBadRequest).Send(mapper.FromClusterErrorToHTTPResponse(ErrorAccountInvalid))
	}
	if c.Get(clusterauth.HeaderAccount) != c.Params("id") {
		return c.Status(fiber.StatusBadRequest).Send(mapper.FromClusterErrorToHTTPResponse(ErrorAccountMismatch))
	}
	links, servers := h.release(c.Context(), account)
	return c.Send(mapper.FromClusterReleaseToHTTPResponse(account, links, servers))
}
