// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"fmt"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// readRenewal is what a server reads of a machine before it writes its token.
func readRenewal(t *testing.T, r Repository, id, userID int64) MachineRenewal {
	t.Helper()
	m, err := r.GetMachine(context.Background(), id, userID)
	if err != nil {
		t.Fatal(err)
	}
	number, err := r.AgentTokenNumber(context.Background(), userID)
	if err != nil {
		t.Fatal(err)
	}
	return MachineRenewal{MachineID: id, TokenHash: m.TokenHash, Number: number, From: m.RenewFrom, ConfirmedAt: m.ConfirmedAt}
}

// Each case is what one server writes after another has moved the row on.
func TestLateMachineTokenWrites(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		ctx := context.Background()
		mustCreate(t, db, &model.Machine{ID: 9, UserID: 5, TokenHash: "old"})
		row := func() (m model.Machine) {
			t.Helper()
			if err := db.First(&m, 9).Error; err != nil {
				t.Fatal(err)
			}
			return m
		}
		since := time.Now().UTC().Add(-time.Minute)
		if err := r.RecordMachineConnection(ctx, 9, "10.0.0.1", "a", since, since); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if _, err := r.RaiseAgentTokenNumber(ctx, 5, since, since, nil); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := r.ConfirmMachine(ctx, 9, 5, "10.0.0.1", 2, since); err != nil {
			t.Fatal(err)
		}

		// What a server read before it writes.
		read := func() MachineRenewal { t.Helper(); return readRenewal(t, r, 9, 5) }
		set := func(rn MachineRenewal, hash string) bool {
			t.Helper()
			kept, err := r.SetNextMachineToken(ctx, rn, hash)
			if err != nil {
				t.Fatal(err)
			}
			return kept
		}
		ended := func(rn MachineRenewal) bool {
			t.Helper()
			ok, err := r.EndMachineRenewal(ctx, rn)
			if err != nil {
				t.Fatal(err)
			}
			return ok
		}
		promote := func(current, next string) bool {
			t.Helper()
			ok, err := r.PromoteMachineToken(ctx, 9, current, next)
			if err != nil {
				t.Fatal(err)
			}
			return ok
		}

		// Many servers, one yes: one token.
		first := read()
		kept := make(chan bool)
		for i := range 8 {
			go func() {
				ok, err := r.SetNextMachineToken(ctx, first, fmt.Sprint("for2-", i))
				if err != nil {
					t.Error(err)
				}
				kept <- ok
			}()
		}
		won := 0
		for range 8 {
			if <-kept {
				won++
			}
		}
		if won != 1 {
			t.Fatalf("%d tokens made", won)
		}
		next := row().NextTokenHash

		if promote("old", "nothing") || !promote("old", next) || promote("old", next) {
			t.Error("a promotion is reported once, when it wrote")
		}
		// Renewed already: the late writer makes and takes back nothing.
		if set(first, "late") || ended(first) || row().NextTokenHash != "" || row().RenewNumber != 2 {
			t.Errorf("after the renewal: %+v", row())
		}

		// Somebody else left. A decision read before that is worth nothing.
		if _, err := r.RaiseAgentTokenNumber(ctx, 5, time.Now().Add(time.Hour), since, nil); err != nil {
			t.Fatal(err)
		}
		if ok, err := r.ConfirmMachine(ctx, 9, 5, "10.0.0.1", 2, since); err != nil || ok {
			t.Errorf("a yes for the number before: %v %v", ok, err)
		}
		confirm := func() {
			t.Helper()
			if ok, err := r.ConfirmMachine(ctx, 9, 5, "10.0.0.1", 3, since); err != nil || !ok {
				t.Fatal(ok, err)
			}
		}
		confirm()
		if set(first, "for1") {
			t.Error("a token for the number before was kept")
		}
		// A newer yes is not undone by what was decided under the one before.
		older := read()
		if !set(older, "for3") {
			t.Fatal("not kept")
		}
		time.Sleep(2 * time.Millisecond)
		confirm()
		if ended(older) || row().RenewNumber != 3 {
			t.Errorf("a late cancel: %+v", row())
		}
		// The same yes, read again, is taken back once.
		if now := read(); !ended(now) || ended(now) {
			t.Error("a token already made ends the renewal once")
		}
	})
}

// That a token was not kept is said of the address it went to: at another, the
// account's person is asked the whole question again.
func TestAnotherAddressAsksTheWholeQuestionAgain(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		ctx := context.Background()
		at := time.Now().UTC()
		mustCreate(t, db, &model.Machine{ID: 9, UserID: 5, TokenHash: "old", ConnectedFrom: "10.0.0.1", TokenNotKeptAt: &at})
		for _, tc := range []struct {
			from string
			said bool
		}{{"10.0.0.1", true}, {"192.0.2.66", false}, {"10.0.0.1", false}} {
			if err := r.RecordMachineConnection(ctx, 9, tc.from, "a", at, at); err != nil {
				t.Fatal(err)
			}
			m, err := r.GetMachine(ctx, 9, 5)
			if err != nil {
				t.Fatal(err)
			}
			if (m.TokenNotKeptAt != nil) != tc.said {
				t.Errorf("from %s: not kept at %v", tc.from, m.TokenNotKeptAt)
			}
		}
	})
}
