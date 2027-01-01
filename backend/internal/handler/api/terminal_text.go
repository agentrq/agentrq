// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

// terminalReader is what this package reads of the *terminaltext.Store.
type terminalReader interface {
	OfWorkspace(ctx context.Context, personID, userID, workspaceID, machineID int64) entity.TerminalText
}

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
			monoflake.IDFromBase62(signedin.PersonID(c)).Int64(),
			monoflake.IDFromBase62(signedin.AccountID(c)).Int64(),
			monoflake.IDFromBase62(c.Params("id")).Int64(), 0)
		return c.Send(mapper.FromTerminalTextEntityToHTTPResponse(text))
	}
}
