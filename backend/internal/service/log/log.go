// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package log

import (
	"os"
	"time"

	"github.com/agentrq/agentrq/backend/internal/service/config"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

// Setup makes zlog's global logger stamp every line with the app's name,
// version and environment and a UTC time, and routes library logs to it.
// An agentrq-pro build's lines carry its own version too, as pro_version,
// when licensed: the server runs under a licensed edition.
// It starts from a fresh logger, so calling it again adds no fields twice.
func Setup(cfg config.Service, licensed bool) {
	zerolog.TimestampFunc = func() time.Time {
		return time.Now().UTC()
	}
	zerolog.DurationFieldUnit = time.Millisecond
	fields := zerolog.New(os.Stderr).With().
		Timestamp().
		Str("name", cfg.AppShortName()).
		Str("version", cfg.Version()).
		Str("env", cfg.Env())
	if licensed && config.ProVersion != "" {
		fields = fields.Str("pro_version", config.ProVersion)
	}
	log.Logger = fields.Logger()
	RouteLibraryLogs()
}
