// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clusteraccounts

import (
	"context"

	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/service/recovery"
)

// The results an account's git sync check on joining is counted by.
const (
	GitSyncQueued = "queued"
	GitSyncClean  = "clean"
	GitSyncError  = "error"
)

// GitSyncOnJoin is the owned set's onJoin: it asks retry, in the
// background, whether the account's last git sync push failed and queue it
// again, so that only the account's owner retries it, and tells observe the
// result. retry is crud's GitSyncJoined.
func GitSyncOnJoin(ctx context.Context, retry func(context.Context, int64) (bool, error), observe func(result string)) func(int64) {
	return func(account int64) {
		go func() {
			defer recovery.Log("[cluster] retrying an account's git sync")
			queued, err := retry(ctx, account)
			result := GitSyncClean
			switch {
			case err != nil:
				result = GitSyncError
				zlog.Warn().Err(err).Int64("user", account).Msg("[cluster] read an account's failed git sync")
			case queued:
				result = GitSyncQueued
			}
			observe(result)
		}()
	}
}
