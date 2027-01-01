// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
)

// registerAdminMailingRoutes adds the emails an admin writes to every account.
func (h *handler) registerAdminMailingRoutes(r fiber.Router) {
	if h.mailing == nil {
		return
	}
	g := r.Group("/email/mailings")
	g.Get("/", h.getAdminMailings())
	g.Post("/preview", h.adminMailing(h.previewMailing))
	g.Post("/test", h.adminMailing(h.testMailing))
	g.Put("/rate", h.adminMailing(h.setMailingRate))
	g.Post("/:id/send", h.adminMailing(h.sendMailing))
	g.Post("/:id/stop", h.adminMailing(h.stopMailing))
}

// adminMailing is a handler of a write: refused from another site, whose post
// goes with the session cookie from the same domain.
func (h *handler) adminMailing(f func(context.Context, fiber.Ctx) ([]byte, error)) fiber.Handler {
	return func(c fiber.Ctx) error {
		if h.fromAnotherSite(c) {
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": _errOtherSite})
		}
		ctx, cancel := newContext(c)
		defer cancel()
		body, err := f(ctx, c)
		if err != nil {
			return mailError(c, err)
		}
		if body == nil {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		c.Set(_headerContentType, _mimeJSON)
		return c.Send(body)
	}
}

func (h *handler) getAdminMailings() fiber.Handler {
	return func(c fiber.Ctx) error {
		ctx, cancel := newContext(c)
		defer cancel()
		overview, err := h.mailing.Overview(ctx, adminID(c))
		if err != nil {
			return mailError(c, err)
		}
		c.Set(_headerContentType, _mimeJSON)
		return c.Send(mapper.FromMailingOverviewEntityToHTTPResponse(overview))
	}
}

func (h *handler) previewMailing(ctx context.Context, c fiber.Ctx) ([]byte, error) {
	rq := mapper.FromHTTPRequestToMailingTextEntity(c)
	if rq == nil {
		return nil, nil
	}
	preview, err := h.mailing.Preview(ctx, adminID(c), *rq)
	if err != nil {
		return nil, err
	}
	return mapper.FromMailingPreviewEntityToHTTPResponse(preview), nil
}

func (h *handler) testMailing(ctx context.Context, c fiber.Ctx) ([]byte, error) {
	rq := mapper.FromHTTPRequestToTestMailingRequestEntity(c)
	if rq == nil {
		return nil, nil
	}
	rq.AdminID = adminID(c)
	tested, err := h.mailing.Test(ctx, *rq)
	if err != nil {
		return nil, err
	}
	return mapper.FromTestedMailingEntityToHTTPResponse(tested), nil
}

func (h *handler) setMailingRate(ctx context.Context, c fiber.Ctx) ([]byte, error) {
	n, ok := mapper.FromHTTPRequestToMailingRateEntity(c)
	if !ok {
		return nil, nil
	}
	return []byte("{}"), h.mailing.SetRate(ctx, n)
}

func (h *handler) sendMailing(ctx context.Context, c fiber.Ctx) ([]byte, error) {
	m, err := h.mailing.Send(ctx, adminID(c), monoflake.IDFromBase62(c.Params("id")).Int64())
	if err != nil {
		return nil, err
	}
	return mapper.FromMailingEntityToHTTPResponse(m), nil
}

func (h *handler) stopMailing(ctx context.Context, c fiber.Ctx) ([]byte, error) {
	return []byte("{}"), h.mailing.Stop(ctx, monoflake.IDFromBase62(c.Params("id")).Int64())
}
