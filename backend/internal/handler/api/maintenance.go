// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"

	"github.com/gofiber/fiber/v3"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
)

// Maintenance is the part of the maintenance controller the routes use.
type Maintenance interface {
	Now() entity.Maintenance
	Status(ctx context.Context) (entity.MaintenanceStatus, error)
	Start(ctx context.Context, rq entity.MaintenanceRequest) error
	Update(ctx context.Context, rq entity.MaintenanceRequest) error
	End(ctx context.Context) error
}

// registerMaintenanceRoute answers anybody, signed in or not, whether
// maintenance lasts. It reads no database, and the maintenance page asks it.
func (h *handler) registerMaintenanceRoute() {
	if h.maintenance == nil {
		return
	}
	h.router.Get("/maintenance", func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		c.Set(fiber.HeaderCacheControl, "no-store")
		return c.Send(mapper.FromMaintenanceEntityToHTTPResponse(h.maintenance.Now()))
	})
}

func (h *handler) registerAdminMaintenanceRoutes(r fiber.Router) {
	if h.maintenance == nil {
		return
	}
	g := r.Group("/maintenance")
	g.Get("/", h.adminMaintenance(nil))
	g.Post("/start", h.adminMaintenance(withMaintenanceRequest(h.maintenance.Start)))
	g.Put("/", h.adminMaintenance(withMaintenanceRequest(h.maintenance.Update)))
	g.Post("/end", h.adminMaintenance(func(ctx context.Context, _ fiber.Ctx) (bool, error) { return true, h.maintenance.End(ctx) }))
}

// withMaintenanceRequest reads what the admin says for f; false, it cannot be
// read.
func withMaintenanceRequest(f func(context.Context, entity.MaintenanceRequest) error) func(context.Context, fiber.Ctx) (bool, error) {
	return func(ctx context.Context, c fiber.Ctx) (bool, error) {
		rq := mapper.FromHTTPRequestToMaintenanceRequestEntity(c)
		if rq == nil {
			return false, nil
		}
		return true, f(ctx, *rq)
	}
}

// adminMaintenance makes the change, if any, and answers where it then
// stands.
func (h *handler) adminMaintenance(change func(context.Context, fiber.Ctx) (bool, error)) fiber.Handler {
	return func(c fiber.Ctx) error {
		ctx, cancel := newContext(c)
		defer cancel()
		if change != nil {
			if h.fromAnotherSite(c) {
				return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": _errOtherSite})
			}
			read, err := change(ctx, c)
			if err != nil {
				return sendError(c, err)
			}
			if !read {
				return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
			}
		}
		status, err := h.maintenance.Status(ctx)
		if err != nil {
			return sendError(c, err)
		}
		c.Set(_headerContentType, _mimeJSON)
		return c.Send(mapper.FromMaintenanceStatusEntityToHTTPResponse(status))
	}
}
