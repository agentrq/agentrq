// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"net/http"

	"github.com/gofiber/fiber/v3"
	zlog "github.com/rs/zerolog/log"

	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

func (h *handler) updateBlockerTaskIDs() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		if appOf(c) != nil {
			return refuseAppLink(c)
		}
		rq := mapper.FromHTTPRequestToUpdateBlockerTaskIDsRequestEntity(c)
		if rq == nil {
			return c.Status(http.StatusUnprocessableEntity).Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)
		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.UpdateBlockerTaskIDs(ctx, *rq)
		if err != nil {
			zlog.Error().Err(err).Msg("Failed to update a task's blockers")
			e, status := mapper.FromErrorToHTTPResponse(err)
			return c.Status(status).Send(e)
		}
		h.bus.Publish(rq.WorkspaceID, rq.UserID, eventbus.Event{
			Type:    "task.updated",
			Payload: mapper.FromEntityTaskToView(rs.Task),
		})
		return c.Status(http.StatusOK).Send(mapper.FromUpdateBlockerTaskIDsResponseEntityToHTTPResponse(rs))
	}
}
