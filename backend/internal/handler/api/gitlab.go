// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"net/http"

	"github.com/gofiber/fiber/v3"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

// registerGitLabRoutes name the GitLab skills are imported from, and connect
// the account to the server's GitLab application, for its private projects.
// As with GitHub, GitLab returns the person to the web app, which posts what
// GitLab sent with the session cookie.
func (h *handler) registerGitLabRoutes() {
	r := h.router.Group("/gitlab")
	r.Get("", h.getGitLabConnection()).Name("gitlab_connection:read")
	r.Post("/connection", h.connectGitLab()).Name("gitlab_connection:create")
	r.Delete("/connection", h.disconnectGitLab()).Name("gitlab_connection:delete")
}

func (h *handler) getGitLabConnection() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.GetGitLabConnection(ctx, entity.GetGitLabConnectionRequest{UserID: signedin.AccountID(c)})
		if err != nil {
			return sendSkillError(c, err)
		}
		rs.AuthorizeURL, rs.WriteAuthorizeURL = h.ownLink(c, rs.AuthorizeURL), h.ownLink(c, rs.WriteAuthorizeURL)
		return c.Send(mapper.FromGitLabConnectionResponseEntityToHTTPResponse(rs))
	}
}

func (h *handler) connectGitLab() fiber.Handler {
	return func(c fiber.Ctx) error {
		if onAnotherAccount(c) {
			return refuseOtherAccount(c)
		}
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToConnectGitLabRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)
		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.ConnectGitLab(ctx, *rq)
		if err != nil {
			return sendSkillError(c, err)
		}
		auditOK(c, audit.AccountGitLabConnect).Msg("GitLab connected")
		return c.Send(mapper.FromGitLabConnectionResponseEntityToHTTPResponse(rs))
	}
}

func (h *handler) disconnectGitLab() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		ctx, cancel := newContext(c)
		defer cancel()
		if err := h.crud.DisconnectGitLab(ctx, entity.DisconnectGitLabRequest{UserID: signedin.AccountID(c)}); err != nil {
			return sendSkillError(c, err)
		}
		auditOK(c, audit.AccountGitLabDisconnect).Msg("GitLab disconnected")
		c.Status(http.StatusNoContent)
		return nil
	}
}
