// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package log

import (
	"bytes"
	"errors"
	stdlog "log"
	"os"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	old := log.Logger
	log.Logger = zerolog.New(&buf)
	t.Cleanup(func() { log.Logger = old })
	return &buf
}

func TestRouteLibraryLogs(t *testing.T) {
	oldFlags := stdlog.Flags()
	t.Cleanup(func() {
		stdlog.SetOutput(os.Stderr)
		stdlog.SetFlags(oldFlags)
	})
	RouteLibraryLogs()

	buf := captureLog(t)
	stdlog.Printf("http: TLS handshake error from %s: EOF", "1.2.3.4:5")
	want := `{"level":"warn","message":"http: TLS handshake error from 1.2.3.4:5: EOF"}`
	if got := strings.TrimSpace(buf.String()); got != want {
		t.Errorf("logged %s, want %s", got, want)
	}
}

func TestCronLogsErrorsOnly(t *testing.T) {
	buf := captureLog(t)
	Cron{}.Info("wake", "now", "00:00")
	if buf.Len() != 0 {
		t.Errorf("an info line was logged: %q", buf.String())
	}
	Cron{}.Error(errors.New("job panicked"), "panic", "entry", 1)
	want := `{"level":"error","error":"job panicked","entry":1,"message":"[cron] panic"}`
	if got := strings.TrimSpace(buf.String()); got != want {
		t.Errorf("logged %s, want %s", got, want)
	}
}
