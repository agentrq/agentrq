// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package log

import (
	stdlog "log"
	"strings"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

// RouteLibraryLogs sends what libraries write through Go's standard logger to
// zlog, like net/http's server errors.
func RouteLibraryLogs() {
	stdlog.SetFlags(0)
	stdlog.SetOutput(writer{level: zerolog.WarnLevel})
}

// writer writes each line as a zlog entry at level.
type writer struct {
	level zerolog.Level
}

func (w writer) Write(p []byte) (int, error) {
	log.WithLevel(w.level).Msg(Scrub(strings.TrimSpace(string(p))))
	return len(p), nil
}

// Cron is a cron.Logger that writes to zlog. Like cron's own default, it
// drops the scheduler's routine info lines and keeps its errors.
type Cron struct{}

func (Cron) Info(string, ...any) {}

func (Cron) Error(err error, msg string, keysAndValues ...any) {
	log.Error().Err(err).Fields(keysAndValues).Msg("[cron] " + msg)
}
