// Copyright 2027 Contextual, Inc. https://agentrq.com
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
		if err := r.RecordMachineConnection(ctx, 9, "10.0.0.1", "a", since, since, since); err != nil {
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

// That a token was not kept is said of the connection it went to: once the row
// names another, the account's person is asked the whole question again.
func TestAnotherConnectionAsksTheWholeQuestionAgain(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Microsecond)
		heard := now.Add(-time.Minute)
		first, second := now.Add(-2*time.Second), now.Add(-time.Second)
		mustCreate(t, db, &model.Machine{ID: 9, UserID: 5, TokenHash: "old"})
		if err := r.RecordMachineConnection(ctx, 9, "10.0.0.1", "a", first, heard, heard); err != nil {
			t.Fatal(err)
		}
		for name, tc := range map[string]struct {
			write func() error
			said  bool
		}{
			"its own beat": {func() error {
				return r.TouchMachine(ctx, 9, "10.0.0.1", first, false, time.Now(), heard, "a")
			}, true},
			"its own held beat": {func() error {
				return r.TouchMachine(ctx, 9, "10.0.0.1", first, true, time.Now(), heard, "a")
			}, true},
			"another's held beat that leaves the row": {func() error {
				return r.TouchMachine(ctx, 9, "192.0.2.66", second, true, time.Now(), heard, "b")
			}, true},
			"another's beat that takes it": {func() error {
				return r.TouchMachine(ctx, 9, "192.0.2.66", second, false, time.Now(), heard, "b")
			}, false},
			"another's held beat that takes it": {func() error {
				return r.TouchMachine(ctx, 9, "192.0.2.66", second, true, time.Now().Add(time.Hour), time.Now().Add(time.Minute), "b")
			}, false},
			"a connect, from the same address": {func() error {
				return r.RecordMachineConnection(ctx, 9, "10.0.0.1", "a", second, heard, heard)
			}, false},
		} {
			at := time.Now().UTC()
			if err := db.Model(&model.Machine{}).Where("id = 9").UpdateColumns(map[string]any{
				"instance_id": "a", "connected_from": "10.0.0.1", "connected_at": first, "last_seen_at": at, "token_not_kept_at": at,
			}).Error; err != nil {
				t.Fatal(err)
			}
			if err := tc.write(); err != nil {
				t.Fatal(name, err)
			}
			m, err := r.GetMachine(ctx, 9, 5)
			if err != nil {
				t.Fatal(err)
			}
			if (m.TokenNotKeptAt != nil) != tc.said {
				t.Errorf("%s: not kept at %v", name, m.TokenNotKeptAt)
			}
		}
	})
}
