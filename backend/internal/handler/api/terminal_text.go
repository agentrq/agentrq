// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
)

// getTerminalText answers what the workspace's terminals showed, to who may
// open them; empty when this server holds nothing to show.
func (h *handler) getTerminalText() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		// Terminal output: no cache keeps it.
		c.Set(fiber.HeaderCacheControl, "no-store")
		ctx, cancel := newContext(c)
		defer cancel()

		text := h.terminalTexts.OfWorkspace(ctx,
			monoflake.IDFromBase62(c.Locals("user_id").(string)).Int64(),
			monoflake.IDFromBase62(c.Params("id")).Int64(), 0)
		return c.Send(mapper.FromTerminalTextEntityToHTTPResponse(text))
	}
}
