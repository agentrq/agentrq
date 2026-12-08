// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
)

// registerSecretRoutes adds the account's secrets and the pages of agents'
// requests for one. No route returns a value, and none logs a body.
func (h *handler) registerSecretRoutes() {
	if h.secrets == nil {
		return
	}
	r := h.router.Group("/secrets")
	r.Get("", h.listSecrets())
	r.Post("", h.createSecret())
	r.Put("/:id", h.rotateSecret())
	r.Delete("/:id", h.deleteSecret())
	q := h.router.Group("/secret-requests")
	q.Get("/:token", h.getSecretRequest())
	q.Post("/:token", h.answerSecretRequest())
	q.Post("/:token/decline", h.declineSecretRequest())
}

func (h *handler) listSecrets() fiber.Handler {
	return func(c fiber.Ctx) error {
		ctx, cancel := newContext(c)
		defer cancel()
		secrets, err := h.secrets.List(ctx, sessionUser(c))
		if err != nil {
			return hookError(c, err)
		}
		c.Set(_headerContentType, _mimeJSON)
		return c.Send(mapper.FromSecretEntitiesToHTTPResponse(secrets))
	}
}

func (h *handler) createSecret() fiber.Handler {
	return func(c fiber.Ctx) error {
		rq := mapper.FromHTTPBodyToSecretValueRequest(c.Body())
		if rq == nil {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		ctx, cancel := newContext(c)
		defer cancel()
		s, err := h.secrets.Create(ctx, sessionUser(c), rq.Name, rq.Value)
		if err != nil {
			return hookError(c, err)
		}
		c.Set(_headerContentType, _mimeJSON)
		return c.Status(fiber.StatusCreated).Send(mapper.FromSecretEntityToHTTPResponse(s))
	}
}

func (h *handler) rotateSecret() fiber.Handler {
	return func(c fiber.Ctx) error {
		id := monoflake.IDFromBase62(c.Params("id")).Int64()
		rq := mapper.FromHTTPBodyToSecretValueRequest(c.Body())
		if id == 0 || rq == nil || rq.Name != "" {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		ctx, cancel := newContext(c)
		defer cancel()
		s, err := h.secrets.Rotate(ctx, sessionUser(c), id, rq.Value)
		if err != nil {
			return hookError(c, err)
		}
		c.Set(_headerContentType, _mimeJSON)
		return c.Send(mapper.FromSecretEntityToHTTPResponse(s))
	}
}

func (h *handler) deleteSecret() fiber.Handler {
	return func(c fiber.Ctx) error {
		id := monoflake.IDFromBase62(c.Params("id")).Int64()
		if id == 0 {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		ctx, cancel := newContext(c)
		defer cancel()
		if err := h.secrets.Delete(ctx, sessionUser(c), id); err != nil {
			return hookError(c, err)
		}
		return c.SendStatus(fiber.StatusNoContent)
	}
}

func (h *handler) getSecretRequest() fiber.Handler {
	return func(c fiber.Ctx) error {
		ctx, cancel := newContext(c)
		defer cancel()
		req, err := h.secrets.Request(ctx, sessionUser(c), c.Params("token"))
		if err != nil {
			return hookError(c, err)
		}
		c.Set(_headerContentType, _mimeJSON)
		return c.Send(mapper.FromSecretRequestEntityToHTTPResponse(req))
	}
}

func (h *handler) answerSecretRequest() fiber.Handler {
	return func(c fiber.Ctx) error {
		rq := mapper.FromHTTPBodyToSecretValueRequest(c.Body())
		if rq == nil || rq.Name != "" {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		ctx, cancel := newContext(c)
		defer cancel()
		userID := sessionUser(c)
		req, err := h.secrets.Answer(ctx, userID, c.Params("token"), rq.Value)
		if err != nil {
			return hookError(c, err)
		}
		waiting := h.answerAgent(ctx, userID, req, func(srv workspaceServer) error {
			return srv.RespondToSecretElicitation(req.ElicitationID)
		})
		c.Set(_headerContentType, _mimeJSON)
		return c.Send(mapper.FromSecretRequestAnswerToHTTPResponse(req, waiting))
	}
}

func (h *handler) declineSecretRequest() fiber.Handler {
	return func(c fiber.Ctx) error {
		ctx, cancel := newContext(c)
		defer cancel()
		userID := sessionUser(c)
		req, err := h.secrets.Decline(ctx, userID, c.Params("token"))
		if err != nil {
			return hookError(c, err)
		}
		waiting := h.answerAgent(ctx, userID, req, func(srv workspaceServer) error {
			return srv.RespondToElicitation(req.ElicitationID, "decline", nil)
		})
		c.Set(_headerContentType, _mimeJSON)
		return c.Send(mapper.FromSecretRequestAnswerToHTTPResponse(req, waiting))
	}
}

// answerAgent gives the waiting elicit its answer, the secret's name and
// never its value, and reports whether it was still waiting. One that
// stopped waiting has its question closed, as an answer to it in the task
// would.
func (h *handler) answerAgent(ctx context.Context, userID int64, req entity.SecretRequest, answer func(workspaceServer) error) bool {
	owner := monoflake.ID(userID).String()
	srv := h.mcpManager.Get(req.WorkspaceID, owner)
	if srv != nil && answer(srv) == nil {
		return true
	}
	rs, err := h.crud.CloseExpiredElicitation(ctx, entity.CloseExpiredElicitationRequest{
		WorkspaceID: req.WorkspaceID, TaskID: req.TaskID, UserID: owner, RequestID: req.ElicitationID,
	})
	if err == nil && rs.Closed {
		h.bus.Publish(req.WorkspaceID, owner, eventbus.Event{Type: "task.updated", Payload: mapper.FromEntityTaskToView(rs.Task)})
	}
	return false
}
