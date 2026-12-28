// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"errors"
	"strings"

	"github.com/gofiber/fiber/v3"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/controller/mailing"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
)

// registerPublicMailRoutes adds where the unsubscribe link of a news email
// leads. It takes no session: the link's signed token is the credential.
// Opening it only asks, as mail scanners open every link; a POST unsubscribes,
// the page's button or a mail program's own (RFC 8058).
func (h *handler) registerPublicMailRoutes() {
	if h.mailing == nil {
		return
	}
	path := strings.TrimPrefix(mailing.UnsubscribePath, "/api/v1")
	h.router.Get(path, h.askUnsubscribe())
	h.router.Post(path, h.unsubscribe())
}

func (h *handler) askUnsubscribe() fiber.Handler {
	return func(c fiber.Ctx) error {
		if c.Query("token") == mailing.TestToken {
			return unsubscribePage(c, fiber.StatusOK, entity.UnsubscribeTestLink)
		}
		if !h.mailing.Unsubscribable(c.Query("token")) {
			return unsubscribePage(c, fiber.StatusNotFound, entity.UnsubscribeBadLink)
		}
		return unsubscribePage(c, fiber.StatusOK, entity.UnsubscribeAsk)
	}
}

func (h *handler) unsubscribe() fiber.Handler {
	return func(c fiber.Ctx) error {
		if c.Query("token") == mailing.TestToken {
			return unsubscribePage(c, fiber.StatusOK, entity.UnsubscribeTestLink)
		}
		ctx, cancel := newContext(c)
		defer cancel()
		err := h.mailing.Unsubscribe(ctx, c.Query("token"))
		switch {
		case errors.Is(err, entity.ErrNotFound):
			return unsubscribePage(c, fiber.StatusNotFound, entity.UnsubscribeBadLink)
		case err != nil:
			zlog.Error().Err(err).Msg("unsubscribe")
			return unsubscribePage(c, fiber.StatusInternalServerError, entity.UnsubscribeFailed)
		}
		return unsubscribePage(c, fiber.StatusOK, entity.UnsubscribeDone)
	}
}

func unsubscribePage(c fiber.Ctx, status int, state entity.UnsubscribeState) error {
	c.Set(_headerContentType, "text/html; charset=utf-8")
	c.Set(fiber.HeaderCacheControl, "no-store")
	c.Set(fiber.HeaderReferrerPolicy, "no-referrer")
	c.Set(fiber.HeaderXFrameOptions, "DENY")
	c.Set(fiber.HeaderXContentTypeOptions, "nosniff")
	c.Set(fiber.HeaderContentSecurityPolicy, "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
	return c.Status(status).Send(mapper.FromUnsubscribeStateEntityToHTTPResponse(state))
}
