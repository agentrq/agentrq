// Copyright 2027 Contextual, Inc. https://agentrq.com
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
//
// They are OpenTelemetry's service.name, service.version and
// deployment.environment.name, written nested, never as keys with dots in
// them: CloudWatch's filters ($.service.name), Logs Insights and OpenSearch
// read a dot as a path, and Loki's json parser makes them service_name and
// so on. Nested, they also never collide with a line's own name or version.
// It starts from a fresh logger, so calling it again adds no fields twice.
func Setup(cfg config.Service, licensed bool) {
	zerolog.TimestampFunc = func() time.Time {
		return time.Now().UTC()
	}
	zerolog.DurationFieldUnit = time.Millisecond
	fields := zerolog.New(os.Stderr).With().
		Timestamp().
		Dict("service", zerolog.Dict().Str("name", cfg.AppShortName()).Str("version", ServiceVersion(cfg.Version(), licensed))).
		Dict("deployment", zerolog.Dict().Dict("environment", zerolog.Dict().Str("name", cfg.Env())))
	log.Logger = fields.Logger()
	RouteLibraryLogs()
}

// shortCommit is how much of the commit service.version keeps, as git's
// short form does.
const shortCommit = 7

// ServiceVersion is service.version, and what GET /api/v1/version answers: the
// releases the server runs (config.Running), and the agentrq commit it was
// built from when there is one, so one field says exactly what is running:
// v0.3.5-0.27.13-1a2b3c4 under agentrq-pro, v0.27.13-1a2b3c4 without.
func ServiceVersion(version string, licensed bool) string {
	v := config.Running(version, licensed)
	if c := config.Commit; c != "" {
		v += "-" + c[:min(len(c), shortCommit)]
	}
	return v
}
