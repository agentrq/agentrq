// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package internalapi

import (
	"strconv"
	"strings"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/clusterauth"
	"github.com/gofiber/fiber/v3"
)

// CRUDPath is where the proxy hands this instance a CRUD event another
// instance made for an account it owns.
const CRUDPath = Prefix + "/crud"

// CRUD serves CRUDPath on routes, the group New returned: apply runs the
// event's in-memory consumers here. It never publishes the event, so nothing
// else runs twice and nothing is forwarded again.
func CRUD(routes fiber.Router, apply func(entity.ClusterCRUDRequest)) {
	routes.Post(strings.TrimPrefix(CRUDPath, Prefix), func(c fiber.Ctx) error {
		rq := mapper.FromHTTPRequestToClusterCRUDRequestEntity(c)
		if rq == nil {
			c.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
			return c.Status(fiber.StatusBadRequest).Send(mapper.FromClusterErrorToHTTPResponse(ErrorEventInvalid))
		}
		if c.Get(clusterauth.HeaderAccount) != strconv.FormatInt(rq.Event.UserID, 10) {
			c.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
			return c.Status(fiber.StatusBadRequest).Send(mapper.FromClusterErrorToHTTPResponse(ErrorAccountMismatch))
		}
		apply(*rq)
		return c.SendStatus(fiber.StatusNoContent)
	})
}
