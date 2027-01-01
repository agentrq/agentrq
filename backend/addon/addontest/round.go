// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addontest

import (
	"context"

	"github.com/agentrq/agentrq/backend/internal/data/writepass"
)

// Maintenance is a context as a Start's while the server is in maintenance:
// addon.Round waits until over is called.
func Maintenance(ctx context.Context) (paused context.Context, over func()) {
	r := rounds(make(chan struct{}))
	return writepass.WithRounds(ctx, r), func() { close(r) }
}

// Stopping is a context as a Start's when the server stops in maintenance:
// addon.Round answers false.
func Stopping(ctx context.Context) context.Context {
	return writepass.WithRounds(ctx, rounds(nil))
}

// rounds is closed once maintenance is over; nil, the server stops.
type rounds chan struct{}

func (r rounds) Begin(ctx context.Context) (func(), bool) {
	if r == nil {
		return nil, false
	}
	select {
	case <-r:
		return func() {}, true
	case <-ctx.Done():
		return nil, false
	}
}
