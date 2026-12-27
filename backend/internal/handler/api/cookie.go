// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import "github.com/gofiber/fiber/v3"

// cookieValues are the values of c's cookies named name, for auth.OwnCookie:
// Fiber's own c.Cookies takes the first, whoever set it.
func cookieValues(c fiber.Ctx, name string) []string {
	var values []string
	for k, v := range c.Request().Header.Cookies() {
		if string(k) == name {
			values = append(values, string(v))
		}
	}
	return values
}
