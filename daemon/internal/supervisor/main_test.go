// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package supervisor

import (
	"context"
	"io"
	"log/slog"
	"os"
	"testing"
)

// TestMain silences the default logger for the whole package.
//
// A supervisor with no logger of its own falls back to it, and several tests
// launch into a folder that already has a config — which is a thing the
// daemon says out loud. Left alone, those lines go to stderr and interleave
// with the test output, so a real failure arrives buried in notices about
// temp directories.
//
// It also leaves the person's own login shell unread: run from an agent a
// service-managed daemon started, the tests would otherwise read it, and
// what it exports would change their results.
func TestMain(m *testing.M) {
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	profileEnv = func() []string { return nil }
	GatewayNodeVersion = func(context.Context, string, []string) ([]byte, error) { return []byte("v22.0.0"), nil }
	os.Exit(m.Run())
}
