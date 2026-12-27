// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"github.com/gofiber/fiber/v3"
	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"

	svclog "github.com/agentrq/agentrq/backend/internal/service/log"
)

// accessLogger is the logger of a request's access line, its path as a log may
// hold it.
func accessLogger(c fiber.Ctx) zerolog.Logger {
	return zlog.Logger.With().Str("path", svclog.Path(c.Path())).Logger()
}
