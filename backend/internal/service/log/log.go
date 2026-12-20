// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package log

import (
	"os"
	"strings"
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
		Dict("service", zerolog.Dict().Str("name", cfg.AppShortName()).Str("version", serviceVersion(cfg.Version(), licensed))).
		Dict("deployment", zerolog.Dict().Dict("environment", zerolog.Dict().Str("name", cfg.Env())))
	log.Logger = fields.Logger()
	RouteLibraryLogs()
}

// shortCommit is how much of the commit service.version keeps, as git's
// short form does.
const shortCommit = 7

// serviceVersion is service.version: the agentrq-pro release when the server
// runs licensed under one, agentrq's version, and the agentrq commit it was
// built from, joined by "-" and each left out when there is none, so one
// field says exactly what is running: v0.3.5-0.27.13-1a2b3c4 under
// agentrq-pro, v0.27.13-1a2b3c4 without. One leading "v", the first part's.
func serviceVersion(version string, licensed bool) string {
	v := version
	if licensed && config.ProVersion != "" {
		v = config.ProVersion + "-" + strings.TrimPrefix(v, "v")
	}
	if c := config.Commit; c != "" {
		v += "-" + c[:min(len(c), shortCommit)]
	}
	return v
}
