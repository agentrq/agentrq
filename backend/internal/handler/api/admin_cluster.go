// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/gofiber/fiber/v3"
	zlog "github.com/rs/zerolog/log"
)

// _clusterUnread is the answer when the live instances cannot be read.
const _clusterUnread = "The live instances could not be read from the database. Try again in a moment."

// registerAdminClusterRoutes adds cluster mode's read-only view, in
// cluster mode only: off, there is no route, and its URL is not found.
func (h *handler) registerAdminClusterRoutes(r fiber.Router) {
	if h.clusterStatus == nil {
		return
	}
	r.Get("/cluster", h.getAdminCluster())
}

func (h *handler) getAdminCluster() fiber.Handler {
	return func(c fiber.Ctx) error {
		ctx, cancel := newContext(c)
		defer cancel()
		c.Set(_headerContentType, _mimeJSON)
		rs, err := h.clusterStatus.Status(ctx)
		if err != nil {
			zlog.Error().Err(err).Msg("admin cluster")
			return c.Status(fiber.StatusServiceUnavailable).Send(mapper.FromMessageToHTTPResponse(_clusterUnread, fiber.StatusServiceUnavailable))
		}
		return c.Send(mapper.FromClusterStatusResponseEntityToHTTPResponse(rs))
	}
}
