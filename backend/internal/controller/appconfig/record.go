// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package appconfig

import (
	"context"
	"time"

	zlog "github.com/rs/zerolog/log"
)

// A write of the workers may hold the lock AddOnsOn needs, where an operator's
// SQLite DSN has no busy timeout.
const (
	recordTries = 5
	recordRetry = 100 * time.Millisecond
)

// RecordAddOnsOn records that the server runs with the add-ons reading blocks
// on. A record that cannot be written is tried again, then left to the next
// start: a server that listens is never stopped for it.
func RecordAddOnsOn(ctx context.Context, stored Controller, blocks []string) {
	err := stored.AddOnsOn(ctx, blocks)
	for range recordTries - 1 {
		if err == nil {
			return
		}
		time.Sleep(recordRetry)
		err = stored.AddOnsOn(ctx, blocks)
	}
	if err != nil {
		zlog.Error().Err(err).Msg("config: could not record that the add-ons are on: until a start does, their settings go on following the ones they took over, and one never recorded may be held off where it should stop the start")
	}
}
