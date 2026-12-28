// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"net/http"

	"github.com/gofiber/fiber/v3"

	crudctl "github.com/agentrq/agentrq/backend/internal/controller/crud"
	"github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

// registerGitSyncRoutes serve where a workspace's skills and memory are
// pushed, on GitHub or GitLab.
func (h *handler) registerGitSyncRoutes(workspaces fiber.Router) {
	workspaces.Get("/:id/git-sync", h.gitSync(crudctl.Controller.GetGitSync)).Name("workspace_git_sync:read")
	workspaces.Put("/:id/git-sync", h.saveGitSync()).Name("workspace_git_sync:update")
	workspaces.Delete("/:id/git-sync", h.deleteGitSync()).Name("workspace_git_sync:delete")
}

// gitSync answers a request naming only the workspace with what run, a
// controller method, makes of it. The controller is read per request.
func (h *handler) gitSync(run func(c crudctl.Controller, ctx context.Context, rq crud.GitSyncRequest) (*crud.GitSyncResponse, error)) fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToGitSyncRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)
		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := run(h.crud, ctx, *rq)
		if err != nil {
			return sendSkillError(c, err)
		}
		return c.Send(mapper.FromGitSyncResponseEntityToHTTPResponse(rs))
	}
}

func (h *handler) saveGitSync() fiber.Handler {
	return func(c fiber.Ctx) error {
		if onAnotherAccount(c) {
			return refuseOtherAccount(c)
		}
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToSaveGitSyncRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)
		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.SaveGitSync(ctx, *rq)
		if err != nil {
			return sendSkillError(c, err)
		}
		return c.Send(mapper.FromGitSyncResponseEntityToHTTPResponse(rs))
	}
}

func (h *handler) deleteGitSync() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToGitSyncRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)
		ctx, cancel := newContext(c)
		defer cancel()
		if err := h.crud.DeleteGitSync(ctx, *rq); err != nil {
			return sendSkillError(c, err)
		}
		c.Status(http.StatusNoContent)
		return nil
	}
}
