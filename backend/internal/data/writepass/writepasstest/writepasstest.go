// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package writepasstest checks how a job behaves around maintenance mode.
package writepasstest

import (
	"bytes"
	"context"
	"testing"

	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/data/writepass"
)

// Stopping is a context whose server stops in maintenance: no round of any
// job's work begins.
func Stopping(ctx context.Context) context.Context { return writepass.WithRounds(ctx, none{}) }

type none struct{}

func (none) Begin(context.Context) (func(), bool) { return nil, false }

// NoRound fails the test unless run, given a context of Stopping, ends with
// no word in the log. Give its job no dependencies: work it does all the same
// panics, which a job recovers and logs.
func NoRound(t *testing.T, run func(ctx context.Context)) {
	t.Helper()
	var said bytes.Buffer
	was := zlog.Logger
	zlog.Logger = zerolog.New(&said)
	defer func() { zlog.Logger = was }()
	run(Stopping(context.Background()))
	if said.Len() != 0 {
		t.Errorf("a round began while the server stops: %s", said.String())
	}
}
