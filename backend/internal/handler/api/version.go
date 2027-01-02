// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"github.com/gofiber/fiber/v3"

	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
)

// registerVersionRoutes tells a signed-in client, such as the desktop app,
// which build the server runs.
func (h *handler) registerVersionRoutes() {
	h.router.Get("/version", h.serverVersion()).Name("version:read")
}

// serverVersion is kept for an hour: clients ask at most that often.
func (h *handler) serverVersion() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(fiber.HeaderCacheControl, "private, max-age=3600")
		return c.JSON(view.ServerVersion{Version: h.version})
	}
}
