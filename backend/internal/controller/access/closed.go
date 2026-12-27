// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package access

import (
	"context"

	"github.com/agentrq/agentrq/backend/internal/service/recovery"
)

// Closing is the closed accounts: see closedaccounts.Accounts, a nil one of
// which closes none.
type Closing interface {
	Closed(userID int64) bool
	Watch(ctx context.Context, userID int64) <-chan struct{}
}

// OrClosed is keptOut, closed too once the account is.
func OrClosed(keptOut func(ctx context.Context, userID int64) <-chan struct{}, closed Closing) func(ctx context.Context, userID int64) <-chan struct{} {
	return func(ctx context.Context, userID int64) <-chan struct{} {
		out, shut := keptOut(ctx, userID), closed.Watch(ctx, userID)
		switch {
		case shut == nil:
			return out
		case out == nil:
			return shut
		}
		either := make(chan struct{})
		recovery.Go("watching a connection", func() {
			select {
			case <-out:
			case <-shut:
			case <-ctx.Done():
				return
			}
			close(either)
		})
		return either
	}
}

// SentNothing is keptOut, and true of a closed account too: nothing is sent to
// it.
func SentNothing(keptOut func(ctx context.Context, userID int64) bool, closed Closing) func(ctx context.Context, userID int64) bool {
	return func(ctx context.Context, userID int64) bool {
		return closed.Closed(userID) || keptOut(ctx, userID)
	}
}
