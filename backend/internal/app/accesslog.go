// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	fiberzerolog "github.com/gofiber/contrib/v3/zerolog"
	"github.com/gofiber/fiber/v3"
	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/service/server"
)

// accessLog logs each request but a preflight, its path without a secret
// request's token.
func accessLog() fiber.Handler {
	return fiberzerolog.New(fiberzerolog.Config{
		GetLogger: func(c fiber.Ctx) zerolog.Logger {
			return zlog.Logger.With().Str("path", server.RedactPath(c.Path())).Logger()
		},
		Fields: []string{"ip", "latency", "method", "error", "status"},
		Next: func(c fiber.Ctx) bool {
			return c.Method() == fiber.MethodOptions
		},
	})
}
