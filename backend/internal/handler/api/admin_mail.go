// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

// registerAdminMailRoutes adds how sending email stands, and a test email.
func (h *handler) registerAdminMailRoutes(r fiber.Router) {
	if h.mail == nil {
		return
	}
	r.Get("/email", h.getAdminMailStatus())
	r.Post("/email/test", h.sendAdminTestEmail())
}

// adminID is who the admin session is.
func adminID(c fiber.Ctx) int64 {
	return monoflake.IDFromBase62(signedin.PersonID(c)).Int64()
}

func (h *handler) getAdminMailStatus() fiber.Handler {
	return func(c fiber.Ctx) error {
		ctx, cancel := newContext(c)
		defer cancel()
		status, err := h.mail.Status(ctx, adminID(c))
		if err != nil {
			return mailError(c, err)
		}
		c.Set(_headerContentType, _mimeJSON)
		return c.Send(mapper.FromMailStatusEntityToHTTPResponse(status))
	}
}

func (h *handler) sendAdminTestEmail() fiber.Handler {
	return func(c fiber.Ctx) error {
		// The session cookie goes with another site's post from the same domain,
		// which needs no preflight.
		if h.fromAnotherSite(c) {
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": _errOtherSite})
		}
		rq := mapper.FromHTTPRequestToSendTestEmailRequestEntity(c)
		if rq == nil {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		rq.AdminID = adminID(c)
		ctx, cancel := newContext(c)
		defer cancel()
		to, err := h.mail.SendTest(ctx, *rq)
		if err != nil {
			return mailError(c, err)
		}
		c.Set(_headerContentType, _mimeJSON)
		return c.Send(mapper.FromSentTestEmailToHTTPResponse(to))
	}
}

func mailError(c fiber.Ctx, err error) error {
	b, status := mapper.FromErrorToHTTPResponse(err)
	if status >= fiber.StatusInternalServerError {
		zlog.Error().Err(err).Msg("admin email")
	}
	c.Set(_headerContentType, _mimeJSON)
	return c.Status(status).Send(b)
}
