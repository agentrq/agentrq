// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"sync"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/license"
)

// headcountTTL is how long a server keeps its count of the accounts before it
// counts again. One it makes or deletes itself is counted at once.
const headcountTTL = 5 * time.Second

// headcount is the count of the accounts, and when it was taken.
type headcount struct {
	mu       sync.Mutex
	accounts int64
	at       time.Time
	// writes counts forget, so a count taken across one is not kept.
	writes int
}

func (h *headcount) forget() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.at = time.Time{}
	h.writes++
}

// LicenseSeats is the license's number of accounts, and how many there are,
// counted as sign-up counts them, without the seats open invitations hold.
// Both are zero when the license sets no number, and nothing is counted then.
// fresh counts now; otherwise a count up to headcountTTL old serves.
func (c *controller) LicenseSeats(ctx context.Context, fresh bool) (entity.LicenseSeats, error) {
	max := license.LimitsOf(ctx, c.license).MaxUsers
	if max <= 0 {
		return entity.LicenseSeats{}, nil
	}
	h := &c.headcount
	h.mu.Lock()
	n, writes, stale := h.accounts, h.writes, time.Since(h.at) >= headcountTTL
	h.mu.Unlock()
	if fresh || stale {
		// Counted outside the lock: a slow count must not hold up the page
		// loads a kept one serves, nor the writes that forget it.
		var err error
		n, err = c.repository.CountUsers(ctx)
		h.mu.Lock()
		// A count that failed is not tried again until the next is due, and
		// the last one serves meanwhile. A request that went away says
		// nothing of the database.
		if h.writes == writes && ctx.Err() == nil {
			if err == nil {
				h.accounts = n
			}
			h.at = time.Now()
		}
		h.mu.Unlock()
		if err != nil {
			return entity.LicenseSeats{}, err
		}
	}
	return entity.LicenseSeats{Accounts: n, Max: int64(max)}, nil
}
