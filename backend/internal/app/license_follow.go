// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"time"

	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	zlog "github.com/rs/zerolog/log"
)

// licenseFollowEvery is how often a server reads the stored license again, so
// that a key saved on another server counts here too without a restart.
var licenseFollowEvery = 5 * time.Second

// follower is the part of the appconfig controller followLicense needs.
type follower interface {
	Follow(ctx context.Context, key string) error
}

// followLicense reads the stored license every interval until ctx ends.
func followLicense(ctx context.Context, f follower, every time.Duration) {
	recovery.Go("license: following the stored key", func() {
		tick := time.NewTicker(every)
		defer tick.Stop()
		failed := false
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			err := f.Follow(ctx, "license")
			// Once per outage, not every few seconds.
			if err != nil && !failed && ctx.Err() == nil {
				zlog.Warn().Err(err).Msg("[license] failed to read the stored license; will try again")
			}
			failed = err != nil
		}
	})
}
