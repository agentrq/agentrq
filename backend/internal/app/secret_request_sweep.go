// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"time"

	zlog "github.com/rs/zerolog/log"
)

// secretRequestSweep is how often agents' expired requests for a secret are
// removed. An expired one is already refused; this only keeps the table
// small.
const secretRequestSweep = time.Hour

type expiredSecretRequests interface {
	DeleteSecretRequestsBefore(ctx context.Context, t time.Time) error
}

// startSecretRequestSweep removes the requests that expired before the
// sweep, every interval until ctx is done.
func startSecretRequestSweep(ctx context.Context, r expiredSecretRequests, interval time.Duration) {
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-t.C:
				if err := r.DeleteSecretRequestsBefore(ctx, now); err != nil {
					zlog.Warn().Err(err).Msg("secret request sweep failed")
				}
			}
		}
	}()
}
