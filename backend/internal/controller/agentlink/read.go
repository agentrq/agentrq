// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentlink

import (
	"context"
	"errors"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/dataerr"
)

// mostBetweenReads is the longest UntilRead leaves between two reads.
const mostBetweenReads = 5 * time.Second

// UntilRead reads again while the database does not answer, first after wait. A
// failed read says nothing of what was asked: taken for "not there", work is
// done twice and people are asked twice. It gives up with the last error once
// ctx is done or most has passed.
func UntilRead(ctx context.Context, wait, most time.Duration, read func() error) error {
	over := time.After(most)
	for {
		err := read()
		if err == nil || errors.Is(err, dataerr.ErrNotFound) || ctx.Err() != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-over:
			return err
		case <-time.After(wait):
		}
		wait = min(2*wait, mostBetweenReads)
	}
}
