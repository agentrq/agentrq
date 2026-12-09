// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
)

const (
	defaultWebhookDeliveryPage = 25
	maxWebhookDeliveryPage     = 100
)

// registerWebhookRoutes adds a workspace's webhooks, and the events one may
// be sent.
func (h *handler) registerWebhookRoutes(workspaces fiber.Router) {
	h.router.Get("/webhooks/eventTypes", h.listWebhookEventTypes())
	workspaces.Get("/:id/webhooks", h.listWebhooks())
	workspaces.Post("/:id/webhooks", h.createWebhook())
	workspaces.Get("/:id/webhooks/:webhookId", h.webhookAction(h.webhookGet))
	workspaces.Patch("/:id/webhooks/:webhookId", h.updateWebhook())
	workspaces.Delete("/:id/webhooks/:webhookId", h.deleteWebhook())
	workspaces.Post("/:id/webhooks/:webhookId/secret/reveal", h.webhookAction(h.webhookReveal))
	workspaces.Post("/:id/webhooks/:webhookId/secret/rotate", h.webhookAction(h.webhookRotate))
	workspaces.Post("/:id/webhooks/:webhookId/test", h.testWebhook())
	workspaces.Get("/:id/webhooks/:webhookId/deliveries", h.listWebhookDeliveries())
	workspaces.Post("/:id/webhooks/:webhookId/deliveries/:deliveryId/redeliver", h.redeliverWebhook())
}

// webhookIDs reads the workspace and webhook a request names, 0 for one
// that is not an id.
func webhookIDs(c fiber.Ctx) (int64, int64) {
	return monoflake.IDFromBase62(c.Params("id")).Int64(), monoflake.IDFromBase62(c.Params("webhookId")).Int64()
}

func webhookError(c fiber.Ctx, err error) error {
	b, status := mapper.FromErrorToHTTPResponse(err)
	if status >= fiber.StatusInternalServerError {
		zlog.Error().Err(err).Msg("webhooks")
	}
	if status == fiber.StatusTooManyRequests {
		c.Set(fiber.HeaderRetryAfter, "60")
	}
	c.Set(_headerContentType, _mimeJSON)
	return c.Status(status).Send(b)
}

func (h *handler) listWebhookEventTypes() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		return c.Send(mapper.FromWebhookEventTypeEntitiesToHTTPResponse(h.webhooks.EventTypes()))
	}
}

func (h *handler) listWebhooks() fiber.Handler {
	return func(c fiber.Ctx) error {
		wsID := monoflake.IDFromBase62(c.Params("id")).Int64()
		if wsID == 0 {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		ctx, cancel := newContext(c)
		defer cancel()
		ws, err := h.webhooks.List(ctx, sessionUser(c), wsID)
		if err != nil {
			return webhookError(c, err)
		}
		c.Set(_headerContentType, _mimeJSON)
		return c.Send(mapper.FromWebhookEntitiesToHTTPResponse(ws))
	}
}

func (h *handler) createWebhook() fiber.Handler {
	return func(c fiber.Ctx) error {
		wsID := monoflake.IDFromBase62(c.Params("id")).Int64()
		rq := mapper.FromHTTPRequestToWebhookRequestEntity(c)
		if wsID == 0 || rq == nil {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		ctx, cancel := newContext(c)
		defer cancel()
		w, err := h.webhooks.Create(ctx, sessionUser(c), wsID, *rq)
		if err != nil {
			return webhookError(c, err)
		}
		c.Set(_headerContentType, _mimeJSON)
		return c.Status(fiber.StatusCreated).Send(mapper.FromWebhookEntityToHTTPResponse(w))
	}
}

// webhookAction answers a request naming a webhook and nothing else with
// the webhook run returns.
func (h *handler) webhookAction(run func(c fiber.Ctx, wsID, id int64) (entity.Webhook, error)) fiber.Handler {
	return func(c fiber.Ctx) error {
		wsID, id := webhookIDs(c)
		if wsID == 0 || id == 0 {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		w, err := run(c, wsID, id)
		if err != nil {
			return webhookError(c, err)
		}
		c.Set(_headerContentType, _mimeJSON)
		return c.Send(mapper.FromWebhookEntityToHTTPResponse(w))
	}
}

func (h *handler) webhookGet(c fiber.Ctx, wsID, id int64) (entity.Webhook, error) {
	ctx, cancel := newContext(c)
	defer cancel()
	return h.webhooks.Get(ctx, sessionUser(c), wsID, id)
}

func (h *handler) webhookReveal(c fiber.Ctx, wsID, id int64) (entity.Webhook, error) {
	ctx, cancel := newContext(c)
	defer cancel()
	return h.webhooks.RevealSecret(ctx, sessionUser(c), wsID, id)
}

func (h *handler) webhookRotate(c fiber.Ctx, wsID, id int64) (entity.Webhook, error) {
	ctx, cancel := newContext(c)
	defer cancel()
	return h.webhooks.RotateSecret(ctx, sessionUser(c), wsID, id)
}

func (h *handler) updateWebhook() fiber.Handler {
	return h.webhookAction(func(c fiber.Ctx, wsID, id int64) (entity.Webhook, error) {
		rq := mapper.FromHTTPRequestToWebhookRequestEntity(c)
		if rq == nil {
			return entity.Webhook{}, &entity.WebhookError{Message: "the body is not a webhook"}
		}
		ctx, cancel := newContext(c)
		defer cancel()
		return h.webhooks.Update(ctx, sessionUser(c), wsID, id, *rq)
	})
}

func (h *handler) deleteWebhook() fiber.Handler {
	return func(c fiber.Ctx) error {
		wsID, id := webhookIDs(c)
		if wsID == 0 || id == 0 {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		ctx, cancel := newContext(c)
		defer cancel()
		if err := h.webhooks.Delete(ctx, sessionUser(c), wsID, id); err != nil {
			return webhookError(c, err)
		}
		return c.SendStatus(fiber.StatusNoContent)
	}
}

func (h *handler) testWebhook() fiber.Handler {
	return func(c fiber.Ctx) error {
		wsID, id := webhookIDs(c)
		if wsID == 0 || id == 0 {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		ctx, cancel := newContext(c)
		defer cancel()
		d, err := h.webhooks.Test(ctx, sessionUser(c), wsID, id)
		if err != nil {
			return webhookError(c, err)
		}
		c.Set(_headerContentType, _mimeJSON)
		return c.Status(fiber.StatusAccepted).Send(mapper.FromWebhookDeliveryEntityToHTTPResponse(d))
	}
}

func (h *handler) listWebhookDeliveries() fiber.Handler {
	return func(c fiber.Ctx) error {
		wsID, id := webhookIDs(c)
		limit := fiber.Query[int](c, "limit", defaultWebhookDeliveryPage)
		if wsID == 0 || id == 0 || limit < 1 || limit > maxWebhookDeliveryPage {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		var before int64
		if s := c.Query("before"); s != "" {
			if before = monoflake.IDFromBase62(s).Int64(); before == 0 {
				return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
			}
		}
		ctx, cancel := newContext(c)
		defer cancel()
		ds, err := h.webhooks.ListDeliveries(ctx, sessionUser(c), wsID, id, before, limit)
		if err != nil {
			return webhookError(c, err)
		}
		c.Set(_headerContentType, _mimeJSON)
		return c.Send(mapper.FromWebhookDeliveryEntitiesToHTTPResponse(ds))
	}
}

func (h *handler) redeliverWebhook() fiber.Handler {
	return func(c fiber.Ctx) error {
		wsID, id := webhookIDs(c)
		deliveryID := monoflake.IDFromBase62(c.Params("deliveryId")).Int64()
		if wsID == 0 || id == 0 || deliveryID == 0 {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		ctx, cancel := newContext(c)
		defer cancel()
		d, err := h.webhooks.Redeliver(ctx, sessionUser(c), wsID, id, deliveryID)
		if err != nil {
			return webhookError(c, err)
		}
		c.Set(_headerContentType, _mimeJSON)
		return c.Status(fiber.StatusAccepted).Send(mapper.FromWebhookDeliveryEntityToHTTPResponse(d))
	}
}
