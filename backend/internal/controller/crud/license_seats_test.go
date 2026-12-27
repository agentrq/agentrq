// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/golang/mock/gomock"
)

func TestLicenseSeats(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("boom")
	e := newTestController(t)
	c := e.controller.(*controller)
	seats := func(fresh bool, accounts, max int64, over bool) {
		t.Helper()
		got, err := c.LicenseSeats(ctx, fresh)
		if err != nil || got != (entity.LicenseSeats{Accounts: accounts, Max: max}) || got.Over() != over {
			t.Fatalf("= %+v (over %v), %v", got, got.Over(), err)
		}
	}
	counts := func(n int64, err error) { e.repo.EXPECT().CountUsers(gomock.Any()).Return(n, err) }

	// No license, or one that sets no number: nothing is counted.
	seats(false, 0, 0, false)
	c.license = maxUsers(0)
	seats(true, 0, 0, false)

	c.license = maxUsers(3)
	counts(3, nil)
	seats(false, 3, 3, false) // exactly as many as allowed
	seats(false, 3, 3, false) // and remembered
	counts(4, nil)
	seats(true, 4, 3, true) // counted now, for the admin
	seats(false, 4, 3, true)
	// Another number of accounts allowed counts at once, with no new count.
	c.license = maxUsers(10)
	seats(false, 4, 10, false)
	// What is remembered runs out, and a write here ends it.
	c.headcount.at = time.Now().Add(-headcountTTL)
	counts(5, nil)
	seats(false, 5, 10, false)
	c.headcount.forget()
	counts(0, boom)
	if _, err := c.LicenseSeats(ctx, false); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	// Not tried again until the next is due: the last count serves.
	seats(false, 5, 10, false)
	// A request that went away leaves the next one to count.
	c.headcount.forget()
	gone, cancel := context.WithCancel(ctx)
	cancel()
	counts(0, context.Canceled)
	if _, err := c.LicenseSeats(gone, false); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	counts(6, nil)
	seats(false, 6, 10, false)
	// A count an account was written during is answered and not kept.
	e.repo.EXPECT().CountUsers(gomock.Any()).DoAndReturn(func(context.Context) (int64, error) {
		c.headcount.forget()
		return 7, nil
	})
	seats(true, 7, 10, false)
	counts(8, nil)
	seats(false, 8, 10, false)
}
