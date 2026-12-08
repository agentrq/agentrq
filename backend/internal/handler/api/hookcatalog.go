// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/gofiber/fiber/v3"
)

// registerHookCatalogRoutes serves the hooks catalog to an account. An
// admin's catalog is in registerAdminHookRoutes. No catalog, no routes.
func (h *handler) registerHookCatalogRoutes() {
	if h.hookCatalog == nil {
		return
	}
	r := h.router.Group("/hooks/catalog")
	r.Get("", h.listHookCatalog(func(ctx context.Context, c fiber.Ctx) (entity.HookCatalog, error) {
		return h.hookCatalog.List(ctx, sessionUser(c))
	}))
	r.Post("/:name/install", h.installCatalogHook(func(ctx context.Context, c fiber.Ctx, name string) (entity.Hook, error) {
		return h.hookCatalog.Install(ctx, sessionUser(c), name)
	}))
}

// registerAdminHookCatalogRoutes serves the catalog to an admin, who
// installs from it as built-ins.
func (h *handler) registerAdminHookCatalogRoutes(r fiber.Router) {
	if h.hookCatalog == nil {
		return
	}
	r.Get("/hooks/catalog", h.listHookCatalog(func(ctx context.Context, _ fiber.Ctx) (entity.HookCatalog, error) {
		return h.hookCatalog.ListBuiltIns(ctx)
	}))
	r.Post("/hooks/catalog/:name/install", h.installCatalogHook(func(ctx context.Context, _ fiber.Ctx, name string) (entity.Hook, error) {
		return h.hookCatalog.InstallBuiltIn(ctx, name)
	}))
}

func (h *handler) listHookCatalog(list func(context.Context, fiber.Ctx) (entity.HookCatalog, error)) fiber.Handler {
	return func(c fiber.Ctx) error {
		ctx, cancel := newContext(c)
		defer cancel()
		got, err := list(ctx, c)
		if err != nil {
			return hookError(c, err)
		}
		c.Set(_headerContentType, _mimeJSON)
		return c.Send(mapper.FromHookCatalogEntityToHTTPResponse(got))
	}
}

func (h *handler) installCatalogHook(install func(context.Context, fiber.Ctx, string) (entity.Hook, error)) fiber.Handler {
	return func(c fiber.Ctx) error {
		ctx, cancel := newContext(c)
		defer cancel()
		hook, err := install(ctx, c, c.Params("name"))
		if err != nil {
			return hookError(c, err)
		}
		c.Set(_headerContentType, _mimeJSON)
		return c.Send(mapper.FromHookEntityToHTTPResponse(hook))
	}
}
