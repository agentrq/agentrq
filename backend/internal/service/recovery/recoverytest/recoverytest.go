// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package recoverytest is for tests of what a panic leaves behind.
package recoverytest

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"
)

// message is what package recovery writes.
const message = "recovered from a panic"

type written chan string

func (w written) Write(p []byte) (int, error) {
	var line struct{ In, Message string }
	if json.Unmarshal(bytes.TrimSpace(p), &line) == nil && line.Message == message {
		select {
		case w <- line.In:
		default:
		}
	}
	return len(p), nil
}

// Run runs f, waits until a panic has been recovered in what it started, on
// this goroutine or another, and returns what the error line names.
func Run(t testing.TB, f func()) string {
	t.Helper()
	w := make(written, 16)
	old := zlog.Logger
	zlog.Logger = zerolog.New(w)
	defer func() { zlog.Logger = old }()
	f()
	select {
	case in := <-w:
		return in
	case <-time.After(10 * time.Second):
		t.Error("no panic was recovered")
		return ""
	}
}

// Want is Run, failing unless the line names in.
func Want(t testing.TB, in string, f func()) {
	t.Helper()
	if got := Run(t, f); got != in {
		t.Errorf("recovered in %q, want %q", got, in)
	}
}
