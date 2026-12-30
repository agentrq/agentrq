// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"net/http"

	"github.com/gofiber/fiber/v3"

	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
)

// retryAfter is the seconds a client is asked to wait after a 503.
const retryAfter = "5"

// tryAgainSoon names on every 503 when to try again. Without it the web app
// backs off for longer each time, and refuses a person's click for up to a
// minute after the server is back.
func tryAgainSoon(c fiber.Ctx) error {
	err := c.Next()
	if c.Response().StatusCode() == http.StatusServiceUnavailable && len(c.Response().Header.Peek(fiber.HeaderRetryAfter)) == 0 {
		c.Set(fiber.HeaderRetryAfter, retryAfter)
	}
	return err
}

// notChecked answers a request whose check of a right did not say yes: refused
// when it said no, and never when it failed, which refuses nobody anything.
func notChecked(c fiber.Ctx, err error, refused string) error {
	if err == nil {
		return c.Status(http.StatusForbidden).JSON(fiber.Map{"error": refused})
	}
	c.Set(_headerContentType, _mimeJSON)
	body, status := mapper.FromErrorToHTTPResponse(err)
	return c.Status(status).Send(body)
}
