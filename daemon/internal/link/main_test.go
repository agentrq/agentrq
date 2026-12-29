// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package link

import (
	"context"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/agentrq/agentrq/daemon/internal/supervisor"
)

// TestMain silences the default logger, for the same reason the supervisor's
// tests do: a supervisor with no logger of its own falls back to it, and the
// notices it writes would otherwise interleave with the output of whichever
// test actually failed.
func TestMain(m *testing.M) {
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	supervisor.GatewayNodeVersion = func(context.Context, string, []string) ([]byte, error) { return []byte("v22.0.0"), nil }
	// Set once, before any session's watcher can read them, and short, so no
	// watcher outlives its test by long.
	devChannelWait, devChannelPoll, devChannelRetry = 5*time.Second, time.Millisecond, 100*time.Millisecond
	os.Exit(m.Run())
}
