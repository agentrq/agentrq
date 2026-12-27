// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/agentrq/agentrq/backend/audit"
)

// The add-ons' routes that need no sign-in, for requests from outside that
// prove themselves, such as by a signature.

const (
	// _publicPath is where they are, under the API's base path.
	_publicPath = "/public"
	// _maxPublicBody is the largest body one takes: more than a signed
	// notice needs, and little for a sender nobody knows yet to make the
	// server work through.
	_maxPublicBody = 1 << 20
)

// registerAddOnPublicRoutes adds them, each add-on's under its own name. It
// runs before the sign-in middleware, which is what makes them public.
func (h *handler) registerAddOnPublicRoutes(routes []AddOnRoutes) {
	for _, r := range routes {
		r.Add(h.router.Group(_publicPath+"/addons/"+r.AddOn, publicRequest))
	}
	// Past here a request needs a session: what no add-on answers is not
	// found, whether it is off or was never there.
	h.router.Use(_publicPath, func(c fiber.Ctx) error {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Not Found"})
	})
}

// publicRequest hands a public route a request with nothing of a session, its
// body as it was sent and no larger than _maxPublicBody.
func publicRequest(c fiber.Ctx) error {
	c.Request().Header.DelAllCookies()
	c.Locals(_localAuditActor, audit.ActorService)
	// Unpacked, an encoded body could pass the limit many times over.
	if enc := c.Get(fiber.HeaderContentEncoding); enc != "" && !strings.EqualFold(enc, "identity") {
		return publicRefusal(c, fiber.StatusUnsupportedMediaType, "send the body unencoded")
	}
	if len(c.Request().Body()) > _maxPublicBody {
		return publicRefusal(c, fiber.StatusRequestEntityTooLarge, "request body too large")
	}
	return c.Next()
}

func publicRefusal(c fiber.Ctx, status int, message string) error {
	return c.Status(status).JSON(fiber.Map{"error": fiber.Map{"message": message, "code": status}})
}
