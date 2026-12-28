// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"errors"
	"net/http"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	pushctrl "github.com/agentrq/agentrq/backend/internal/controller/push"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

func (h *handler) registerPushRoutes(pushCtrl pushctrl.Controller) {
	r := h.router.Group("/push")
	r.Get("/vapid-public-key", h.getVAPIDPublicKey(pushCtrl)).Name("push_key:read")
	r.Get("/subscription", h.getPushSubscription(pushCtrl)).Name("push_subscription:read")
	r.Post("/subscribe", h.pushSubscribe(pushCtrl)).Name("push_subscription:create")
	r.Delete("/subscribe", h.pushUnsubscribe(pushCtrl)).Name("push_subscription:delete")
	r.Delete("/subscription", h.pushUnsubscribeByWorkspace(pushCtrl)).Name("push_subscription:delete")
}

func (h *handler) getVAPIDPublicKey(pushCtrl pushctrl.Controller) fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		return c.Send(mapper.FromVAPIDPublicKeyToHTTPResponse(pushCtrl.VAPIDPublicKey()))
	}
}

func (h *handler) pushSubscribe(pushCtrl pushctrl.Controller) fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToSavePushSubscriptionRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}

		rq.UserID = monoflake.IDFromBase62(signedin.PersonID(c)).Int64()
		// What an account does is sent to its own person's subscriptions alone,
		// so one made on another account would never be sent anything.
		if onAnotherAccount(c) {
			return refuseOtherAccount(c)
		}

		ctx, cancel := newContext(c)
		defer cancel()

		// The subscription is the person's; the workspace must be the account's.
		if _, err := h.crud.GetWorkspace(ctx, entity.GetWorkspaceRequest{ID: rq.WorkspaceID, UserID: signedin.AccountID(c)}); err != nil {
			if errors.Is(err, entity.ErrNotFound) {
				err = nil
			}
			return notChecked(c, err, "access denied")
		}

		if err := pushCtrl.SaveSubscription(ctx, entity.SavePushSubscriptionRequest{
			UserID:      rq.UserID,
			WorkspaceID: rq.WorkspaceID,
			Endpoint:    rq.Endpoint,
			P256dh:      rq.P256dh,
			Auth:        rq.Auth,
			UserAgent:   rq.UserAgent,
			Types:       rq.Types,
		}); err != nil {
			if errors.Is(err, entity.ErrPushEndpoint) {
				e, status := mapper.FromErrorToHTTPResponse(err)
				c.Status(status)
				return c.Send(e)
			}
			c.Status(http.StatusInternalServerError)
			return c.JSON(fiber.Map{"error": "failed to save subscription"})
		}
		c.Status(http.StatusCreated)
		return c.JSON(fiber.Map{"status": "subscribed"})
	}
}

func (h *handler) pushUnsubscribe(pushCtrl pushctrl.Controller) fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToDeletePushSubscriptionRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		userID := monoflake.IDFromBase62(signedin.PersonID(c)).Int64()

		ctx, cancel := newContext(c)
		defer cancel()

		if err := pushCtrl.DeleteSubscription(ctx, entity.DeletePushSubscriptionRequest{
			UserID:   userID,
			Endpoint: rq.Endpoint,
		}); err != nil {
			c.Status(http.StatusInternalServerError)
			return c.JSON(fiber.Map{"error": "failed to delete subscription"})
		}
		c.Status(http.StatusNoContent)
		return c.Send([]byte(""))
	}
}

func (h *handler) getPushSubscription(pushCtrl pushctrl.Controller) fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		workspaceIDStr := c.Query("workspaceId")
		endpoint := c.Query("endpoint")
		if workspaceIDStr == "" || endpoint == "" {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}

		userID := monoflake.IDFromBase62(signedin.PersonID(c)).Int64()
		workspaceID := monoflake.IDFromBase62(workspaceIDStr).Int64()

		ctx, cancel := newContext(c)
		defer cancel()

		// Verify user owns this workspace before returning subscription data.
		if _, err := h.crud.GetWorkspace(ctx, entity.GetWorkspaceRequest{ID: workspaceID, UserID: signedin.AccountID(c)}); err != nil {
			if errors.Is(err, entity.ErrNotFound) {
				err = nil
			}
			return notChecked(c, err, "access denied")
		}

		subscribed, err := pushCtrl.CheckSubscription(ctx, entity.CheckPushSubscriptionRequest{
			UserID:      userID,
			WorkspaceID: workspaceID,
			Endpoint:    endpoint,
		})
		if err != nil {
			c.Status(http.StatusInternalServerError)
			return c.JSON(fiber.Map{"error": "failed to check subscription"})
		}

		return c.Send(mapper.FromPushSubscriptionStatusToHTTPResponse(subscribed))
	}
}

func (h *handler) pushUnsubscribeByWorkspace(pushCtrl pushctrl.Controller) fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToDeletePushSubscriptionByWorkspaceRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}

		userID := monoflake.IDFromBase62(signedin.PersonID(c)).Int64()

		ctx, cancel := newContext(c)
		defer cancel()

		// Verify user owns this workspace.
		if _, err := h.crud.GetWorkspace(ctx, entity.GetWorkspaceRequest{ID: rq.WorkspaceID, UserID: signedin.AccountID(c)}); err != nil {
			if errors.Is(err, entity.ErrNotFound) {
				err = nil
			}
			return notChecked(c, err, "access denied")
		}

		if err := pushCtrl.DeleteSubscriptionByWorkspace(ctx, entity.DeletePushSubscriptionByWorkspaceRequest{
			UserID:      userID,
			WorkspaceID: rq.WorkspaceID,
			Endpoint:    rq.Endpoint,
		}); err != nil {
			c.Status(http.StatusInternalServerError)
			return c.JSON(fiber.Map{"error": "failed to delete subscription"})
		}
		c.Status(http.StatusNoContent)
		return c.Send([]byte(""))
	}
}
