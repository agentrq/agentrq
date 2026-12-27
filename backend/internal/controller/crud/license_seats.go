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

// headcountWait is the longest a count may take: a page load waits for it.
var headcountWait = 2 * time.Second

// headcount is the count of the accounts, and when it was taken.
type headcount struct {
	mu       sync.Mutex
	accounts int64
	at       time.Time
	// writes counts forget, so a count taken across one is not kept.
	writes int
	// counting is held while a count runs, so only one does.
	counting sync.Mutex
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
// fresh counts now, after any count already running. Otherwise a count up to
// headcountTTL old serves, and so does the last one while another runs.
func (c *controller) LicenseSeats(ctx context.Context, fresh bool) (entity.LicenseSeats, error) {
	max := license.LimitsOf(ctx, c.license).MaxUsers
	if max <= 0 {
		return entity.LicenseSeats{}, nil
	}
	h := &c.headcount
	h.mu.Lock()
	n, stale := h.accounts, time.Since(h.at) >= headcountTTL
	h.mu.Unlock()
	switch {
	case fresh:
		h.counting.Lock()
	case !stale || !h.counting.TryLock():
		return entity.LicenseSeats{Accounts: n, Max: int64(max)}, nil
	}
	defer h.counting.Unlock()
	h.mu.Lock()
	writes := h.writes
	h.mu.Unlock()
	// Counted outside mu: a slow count must not hold up the page loads a
	// kept one serves, nor the writes that forget it.
	limited, cancel := context.WithTimeout(ctx, headcountWait)
	defer cancel()
	var err error
	n, err = c.repository.CountUsers(limited)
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
	return entity.LicenseSeats{Accounts: n, Max: int64(max)}, nil
}
