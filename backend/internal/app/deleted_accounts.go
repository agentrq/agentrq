// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"fmt"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/deletedaccounts"
)

// newDeletedAccounts follows the deleted accounts, those there now read
// before a request with one of their tokens is, and answers how long each
// one's row is kept.
func newDeletedAccounts(ctx context.Context, repo deletedaccounts.Repository, retention string) (deletedaccounts.Controller, time.Duration, error) {
	kept, err := deletedaccounts.ParseRetention(retention)
	if err != nil {
		return nil, 0, err
	}
	c := deletedaccounts.New(deletedaccounts.Params{Repository: repo, Retention: kept})
	if err := c.Load(ctx); err != nil {
		return nil, 0, fmt.Errorf("deleted accounts: %w", err)
	}
	return c, kept, nil
}
