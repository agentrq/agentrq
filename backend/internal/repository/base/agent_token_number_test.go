// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func TestAgentTokenNumbers(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		ctx := context.Background()
		if all, err := r.ListAgentTokenNumbers(ctx); err != nil || len(all) != 0 {
			t.Fatalf("before anybody left: %v, %v", all, err)
		}
		for i, userID := range []int64{5, 5, 7} {
			want := []int64{1, 2, 1}[i]
			if n, err := r.RaiseAgentTokenNumber(ctx, userID, time.Time{}, time.Time{}, nil); err != nil || n != want {
				t.Errorf("account %d raised to %d, %v; want %d", userID, n, err, want)
			}
		}
		if all, err := r.ListAgentTokenNumbers(ctx); err != nil || !maps.Equal(all, map[int64]int64{5: 2, 7: 1}) {
			t.Errorf("listed %v, %v", all, err)
		}
		for userID, want := range map[int64]int64{5: 2, 9: 0} {
			if n, err := r.AgentTokenNumber(ctx, userID); err != nil || n != want {
				t.Errorf("account %d is at %d, %v; want %d", userID, n, err, want)
			}
		}
		raw, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		raw.Close()
		if _, err := r.ListAgentTokenNumbers(ctx); err == nil {
			t.Error("a failed read answered none")
		}
	})
}

// A machine answers to the token it was sent beside its own, until it has used
// it, and to that one alone from then on.
func TestMachineTokenRenewal(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		ctx := context.Background()
		mustCreate(t, db, &model.Machine{ID: 9, UserID: 5, TokenHash: "old", Enabled: true, RenewNumber: 3}, &model.Machine{ID: 10, UserID: 5, TokenHash: "other", Enabled: true},
			&model.AgentTokenNumber{UserID: 5, Number: 3})
		// A row from before the column holds no value in it.
		db.Exec("UPDATE machines SET next_token_hash = NULL")
		renewal := readRenewal(t, r, 9, 5)
		if kept, err := r.SetNextMachineToken(ctx, renewal, "new"); err != nil || !kept {
			t.Fatal(kept, err)
		}
		// Another connection's would take the place of the one saved.
		if kept, err := r.SetNextMachineToken(ctx, renewal, "second"); err != nil || kept {
			t.Errorf("a second token under one number: %v, %v", kept, err)
		}
		for _, hash := range []string{"old", "new"} {
			if m, err := r.GetMachineByTokenHash(ctx, hash); err != nil || m.ID != 9 || m.TokenNumber != 0 {
				t.Errorf("%s while it waits: %+v, %v", hash, m, err)
			}
		}
		// Not the one that waits: nothing changes.
		if done, err := r.PromoteMachineToken(ctx, 9, "old", "stray"); err != nil || done {
			t.Fatal(done, err)
		}
		if done, err := r.PromoteMachineToken(ctx, 9, "old", "new"); err != nil || !done {
			t.Fatal(done, err)
		}
		m, err := r.GetMachineByTokenHash(ctx, "new")
		if err != nil || m.TokenHash != "new" || m.TokenNumber != 3 || m.NextTokenHash != "" || m.NextTokenNumber != 0 {
			t.Errorf("once used: %+v, %v", m, err)
		}
		if _, err := r.GetMachineByTokenHash(ctx, "old"); err == nil {
			t.Error("the one before it still answers")
		}
		if m, err := r.GetMachineByTokenHash(ctx, "other"); err != nil || m.ID != 10 || m.TokenNumber != 0 {
			t.Errorf("another machine: %+v, %v", m, err)
		}
	})
}

// Raising lets renew the machines connected then and no others: from the address
// each was connected from, and none that two sockets have lately presented.
func TestRaisingLetsTheConnectedMachinesRenew(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		ctx := context.Background()
		now := time.Now().UTC()
		lately, longAgo := now.Add(-time.Second), now.Add(-time.Hour)
		m := func(id int64, change func(*model.Machine)) *model.Machine {
			m := &model.Machine{ID: id, UserID: 5, TokenHash: "h" + strconv.FormatInt(id, 10), Enabled: true,
				InstanceID: "pod", LastSeenAt: &lately, ConnectedFrom: "10.0.0.1"}
			change(m)
			return m
		}
		mustCreate(t, db,
			m(1, func(*model.Machine) {}),
			m(2, func(m *model.Machine) { m.InstanceID = "" }),
			m(3, func(m *model.Machine) { m.LastSeenAt = &longAgo }),
			m(4, func(m *model.Machine) { m.ContestedAt = &lately }),
			m(5, func(m *model.Machine) { m.ContestedAt = &longAgo }),
			m(6, func(m *model.Machine) { m.UserID = 7 }))
		heard, calm := now.Add(-time.Minute), now.Add(-2*time.Minute)
		let := func() (ids []int64) {
			t.Helper()
			var all []model.Machine
			if err := db.Order("id").Find(&all).Error; err != nil {
				t.Fatal(err)
			}
			number, err := r.AgentTokenNumber(ctx, 5)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range all {
				if m.RenewNumber == number && m.RenewFrom == "10.0.0.1" {
					ids = append(ids, m.ID)
				}
			}
			return ids
		}
		if n, err := r.RaiseAgentTokenNumber(ctx, 5, heard, calm, nil); err != nil || n != 1 || !slices.Equal(let(), []int64{1, 5}) {
			t.Fatalf("number %d, %v, let %v", n, err, let())
		}

		// The next leaves out one that has not taken the last and has since
		// moved, and keeps one that has not yet, as an older daemon cannot.
		if err := r.RecordMachineConnection(ctx, 5, "192.0.2.9", "a", time.Now(), now, now); err != nil {
			t.Fatal(err)
		}
		if _, err := r.RaiseAgentTokenNumber(ctx, 5, heard, calm, nil); err != nil || !slices.Equal(let(), []int64{1}) {
			t.Errorf("%v, let %v", err, let())
		}

		// The person confirms one from the address shown, and only that one.
		for _, tc := range []struct {
			id, user int64
			from     string
			want     bool
		}{{2, 5, "10.0.0.1", false}, {5, 5, "10.0.0.1", false}, {5, 7, "192.0.2.9", false}, {5, 5, "192.0.2.9", true}} {
			if ok, err := r.ConfirmMachine(ctx, tc.id, tc.user, tc.from, 2, time.Now().UTC()); err != nil || ok != tc.want {
				t.Errorf("confirming %+v: %v, %v", tc, ok, err)
			}
		}
		if err := r.RecordMachineContested(ctx, 1, now); err != nil {
			t.Fatal(err)
		}
		if _, err := r.RaiseAgentTokenNumber(ctx, 5, heard, calm, nil); err != nil || len(let()) != 0 {
			t.Errorf("after two sockets: %v, let %v", err, let())
		}
		if err := db.Migrator().DropTable(&model.Machine{}); err != nil {
			t.Fatal(err)
		}
		if _, err := r.RaiseAgentTokenNumber(ctx, 5, heard, calm, nil); err == nil {
			t.Error("raised though the machines could not be told")
		}
		if n, _ := r.AgentTokenNumber(ctx, 5); n != 3 {
			t.Errorf("the number moved without them: %d", n)
		}
	})
}

// A machine the person asked about is not renewed by itself, then or later, and
// one of another account is left alone.
func TestRaisingLeavesOutTheMachinesAskedAbout(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		ctx := context.Background()
		now := time.Now().UTC()
		for _, id := range []int64{1, 2} {
			mustCreate(t, db, &model.Machine{ID: id, UserID: 5, InstanceID: "a", LastSeenAt: &now, TokenHash: strconv.FormatInt(id, 10), ConnectedFrom: "10.0.0.1"})
		}
		for _, ask := range [][]int64{{2, 999}, nil} {
			number, err := r.RaiseAgentTokenNumber(ctx, 5, now.Add(-time.Minute), now.Add(-time.Minute), ask)
			if err != nil {
				t.Fatal(err)
			}
			for id, renewed := range map[int64]bool{1: true, 2: false} {
				m, err := r.GetMachine(ctx, id, 5)
				if err != nil {
					t.Fatal(err)
				}
				if got := m.RenewNumber == number; got != renewed {
					t.Errorf("raise %d leaving out %v: machine %d renewed %v", number, ask, id, got)
				}
			}
		}
	})
}

// A renewal is let to the connection that was there: any later one, from the
// same address too, is asked about.
func TestANewConnectionEndsAWaitingRenewal(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		ctx := context.Background()
		now := time.Now().UTC()
		mustCreate(t, db, &model.Machine{ID: 1, UserID: 5, InstanceID: "a", LastSeenAt: &now, TokenHash: "1", ConnectedFrom: "10.0.0.1"})
		if _, err := r.RaiseAgentTokenNumber(ctx, 5, now.Add(-time.Minute), now.Add(-time.Minute), nil); err != nil {
			t.Fatal(err)
		}
		if err := r.RecordMachineConnection(ctx, 1, "10.0.0.1", "a", time.Now(), now, now); err != nil {
			t.Fatal(err)
		}
		if m, err := r.GetMachine(ctx, 1, 5); err != nil || m.RenewNumber != 0 || m.ConnectedAt == nil {
			t.Errorf("renew %d, connected %v, %v", m.RenewNumber, m.ConnectedAt, err)
		}
	})
}

// Two servers holding one machine are two holders of its token, whether the
// second connects or only says it is there; one server again and again is not.
func TestAMachineHeldByAnotherServerIsContested(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		ctx := context.Background()
		now := time.Now().UTC()
		since, old := now.Add(-time.Minute), now.Add(-time.Hour)
		for i, tc := range []struct {
			held      string
			heard     time.Time
			connects  bool
			contested bool
		}{
			// A connect finds any holder another connection; a heartbeat another server.
			{"a", now, true, true}, {"a", now, false, false},
			{"b", now, true, true}, {"b", now, false, true},
			{"b", old, true, false}, {"b", old, false, false},
			{"", now, true, false}, {"", now, false, false},
		} {
			id := int64(i + 1)
			mustCreate(t, db, &model.Machine{ID: id, UserID: 5, InstanceID: tc.held, LastSeenAt: &tc.heard, TokenHash: strconv.Itoa(i)})
			var err error
			if tc.connects {
				err = r.RecordMachineConnection(ctx, id, "10.0.0.1", "a", time.Now(), since, since)
			} else {
				err = r.TouchMachine(ctx, id, "10.0.0.1", since, false, now, since, "a")
			}
			if m, gerr := r.GetMachine(ctx, id, 5); err != nil || gerr != nil || (m.ContestedAt != nil) != tc.contested {
				t.Errorf("%+v: contested %v, %v %v", tc, m.ContestedAt, err, gerr)
			}
		}
	})
}

// The yes of the account's person stands for its address whoever else
// connects, for a while, and not past a later raise.
func TestAConfirmationStandsWhileACopyKeepsConnecting(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		ctx := context.Background()
		now := time.Now().UTC()
		seen := time.Now()
		mustCreate(t, db, &model.Machine{ID: 1, UserID: 5, InstanceID: "a", LastSeenAt: &seen, TokenHash: "1", ConnectedFrom: "10.0.0.1"},
			&model.AgentTokenNumber{UserID: 5, Number: 3})
		renew := func(since time.Time) int64 {
			t.Helper()
			if err := r.RecordMachineConnection(ctx, 1, "10.0.0.66", "a", time.Now(), seen, since); err != nil {
				t.Fatal(err)
			}
			m, err := r.GetMachine(ctx, 1, 5)
			if err != nil {
				t.Fatal(err)
			}
			return m.RenewNumber
		}
		confirm := func() {
			t.Helper()
			db.Model(&model.Machine{}).Where("id = 1").UpdateColumn("connected_from", "10.0.0.1")
			if ok, err := r.ConfirmMachine(ctx, 1, 5, "10.0.0.1", 3, now.Add(-time.Minute)); err != nil || !ok {
				t.Fatal(ok, err)
			}
		}
		confirm()
		if got := renew(now.Add(-time.Minute)); got != 3 {
			t.Errorf("a copy connecting ended the yes: %d", got)
		}
		if got := renew(now.Add(time.Minute)); got != 0 {
			t.Errorf("a yes long past still stands: %d", got)
		}
		confirm()
		// Somebody else leaves: the yes was for before.
		db.Model(&model.Machine{}).Where("id = 1").UpdateColumn("connected_from", "10.0.0.1")
		if _, err := r.RaiseAgentTokenNumber(ctx, 5, seen.Add(-time.Minute), now.Add(-time.Minute), nil); err != nil {
			t.Fatal(err)
		}
		if got := renew(now.Add(-time.Minute)); got != 0 {
			t.Errorf("a yes outlived a raise: %d", got)
		}
	})
}

// A code made before somebody left adds no machine; one already used stays, and
// so do other accounts'.
func TestARaiseEndsUnusedEnrolmentCodes(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		ctx := context.Background()
		now := time.Now().UTC()
		for i, c := range []model.EnrolmentCode{{UserID: 5}, {UserID: 5, UsedAt: &now}, {UserID: 6}} {
			c.ID, c.CodeHash, c.ExpiresAt = int64(i+1), strconv.Itoa(i), now.Add(time.Hour)
			mustCreate(t, db, &c)
		}
		if _, err := r.RaiseAgentTokenNumber(ctx, 5, now, now, nil); err != nil {
			t.Fatal(err)
		}
		var left []int64
		if err := db.Model(&model.EnrolmentCode{}).Order("id").Pluck("id", &left).Error; err != nil || !slices.Equal(left, []int64{2, 3}) {
			t.Errorf("left %v, %v", left, err)
		}
	})
}

// A second holder is seen as such on a server whose clock is not on UTC.
func TestContestedIsComparedInOneZone(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		ctx := context.Background()
		seen := time.Now()
		west := time.FixedZone("west", -8*60*60)
		for id := int64(1); id <= 2; id++ {
			mustCreate(t, db, &model.Machine{ID: id, UserID: 5, InstanceID: "b", LastSeenAt: &seen, TokenHash: strconv.FormatInt(id, 10)})
		}
		if err := r.RecordMachineContested(ctx, 1, time.Now().In(west)); err != nil {
			t.Fatal(err)
		}
		if err := r.TouchMachine(ctx, 2, "10.0.0.1", time.Now(), false, time.Now().In(west), seen.Add(-time.Minute), "a"); err != nil {
			t.Fatal(err)
		}
		if _, err := r.RaiseAgentTokenNumber(ctx, 5, seen.Add(-time.Minute), time.Now().UTC().Add(-time.Minute), nil); err != nil {
			t.Fatal(err)
		}
		for id := int64(1); id <= 2; id++ {
			if m, err := r.GetMachine(ctx, id, 5); err != nil || m.RenewNumber != 0 {
				t.Errorf("machine %d, two holding it, was let renew: %d, %v", id, m.RenewNumber, err)
			}
		}
	})
}

// A token sent and never used gives way to another after a later raise, and
// after the account's person lets the machine in again.
func TestAnUnusedTokenIsGivenUp(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		ctx := context.Background()
		mustCreate(t, db, &model.Machine{ID: 1, UserID: 5, InstanceID: "a", TokenHash: "old", ConnectedFrom: "10.0.0.1"})
		set := func(hash string, number int64) bool {
			t.Helper()
			if err := db.Save(&model.AgentTokenNumber{UserID: 5, Number: number}).Error; err != nil {
				t.Fatal(err)
			}
			db.Model(&model.Machine{}).Where("id = 1").UpdateColumns(map[string]any{"renew_number": number, "renew_from": "10.0.0.1"})
			kept, err := r.SetNextMachineToken(ctx, readRenewal(t, r, 1, 5), hash)
			if err != nil {
				t.Fatal(err)
			}
			return kept
		}
		if !set("a", 1) || set("b", 1) || !set("c", 2) || set("d", 2) {
			t.Error("not one token a number")
		}
		yes := func(since time.Time) {
			t.Helper()
			if ok, err := r.ConfirmMachine(ctx, 1, 5, "10.0.0.1", 2, since); err != nil || !ok {
				t.Fatal(ok, err)
			}
		}
		yes(time.Now().UTC().Add(-time.Minute))
		if !set("e", 2) {
			t.Error("none sent after a new yes")
		}
		// Clicked twice: the token the first brought may still be on its way.
		yes(time.Now().UTC().Add(-time.Minute))
		if set("f", 2) {
			t.Error("a second yes gave up the token just sent")
		}
		// Long after it, another one.
		yes(time.Now().UTC().Add(time.Minute))
		if !set("g", 2) {
			t.Error("none sent after a yes long after")
		}
	})
}

// After the yes of the account's person one token is made. A second connection
// from that address ends the yes, one from elsewhere does not, and the token
// made stays good.
func TestASecondConnectionFromTheAddressEndsTheYes(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		ctx := context.Background()
		now := time.Now().UTC()
		since := now.Add(-time.Minute)
		mustCreate(t, db, &model.Machine{ID: 1, UserID: 5, InstanceID: "a", TokenHash: "old", ConnectedFrom: "10.0.0.1"},
			&model.AgentTokenNumber{UserID: 5, Number: 3})
		yes := func() {
			t.Helper()
			db.Model(&model.Machine{}).Where("id = 1").UpdateColumn("connected_from", "10.0.0.1")
			if ok, err := r.ConfirmMachine(ctx, 1, 5, "10.0.0.1", 3, since); err != nil || !ok {
				t.Fatal(ok, err)
			}
		}
		connect := func(from string) model.Machine {
			t.Helper()
			if err := r.RecordMachineConnection(ctx, 1, from, "a", time.Now(), since, since); err != nil {
				t.Fatal(err)
			}
			m, err := r.GetMachine(ctx, 1, 5)
			if err != nil {
				t.Fatal(err)
			}
			return m
		}
		yes()
		// No token made yet: the machine may connect again to fetch it.
		if m := connect("10.0.0.1"); m.RenewNumber != 3 {
			t.Errorf("ended before a token was made: %d", m.RenewNumber)
		}
		if kept, err := r.SetNextMachineToken(ctx, readRenewal(t, r, 1, 5), "new"); err != nil || !kept {
			t.Fatal(kept, err)
		}
		if m := connect("10.0.0.66"); m.RenewNumber != 3 || m.ConfirmedAt == nil {
			t.Errorf("another address ended it: %d, %v", m.RenewNumber, m.ConfirmedAt)
		}
		if m := connect("10.0.0.1"); m.RenewNumber != 0 || m.ConfirmedAt != nil || m.NextTokenHash != "new" {
			t.Errorf("a second connection: renew %d, confirmed %v, token %q", m.RenewNumber, m.ConfirmedAt, m.NextTokenHash)
		}
		// A new yes, for a machine that never got it, may make another.
		yes()
		if kept, err := r.SetNextMachineToken(ctx, readRenewal(t, r, 1, 5), "again"); err != nil || !kept {
			t.Errorf("no token after a new yes: %v, %v", kept, err)
		}
		if ended, err := r.EndMachineRenewal(ctx, readRenewal(t, r, 1, 5)); err != nil || !ended {
			t.Fatal(ended, err)
		}
		if m, err := r.GetMachine(ctx, 1, 5); err != nil || m.RenewNumber != 0 || m.ConfirmedAt != nil {
			t.Errorf("not ended: %d, %v, %v", m.RenewNumber, m.ConfirmedAt, err)
		}
	})
}

// A raise made while a second connection is being taken finds its address and
// the contest written together, and renews neither.
func TestARaiseSeesAllOfAConnectionOrNone(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		ctx := context.Background()
		now := time.Now().UTC()
		since := now.Add(-time.Minute)
		mustCreate(t, db, &model.Machine{ID: 1, UserID: 5, TokenHash: "old"})
		// Neither has said anything yet but its connect.
		for _, from := range []string{"10.0.0.1", "10.0.0.66"} {
			if err := r.RecordMachineConnection(ctx, 1, from, "a", time.Now(), since, since); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := r.RaiseAgentTokenNumber(ctx, 5, since, since, nil); err != nil {
			t.Fatal(err)
		}
		if m, err := r.GetMachine(ctx, 1, 5); err != nil || m.RenewNumber != 0 {
			t.Errorf("renewed for %q: %d, %v", m.RenewFrom, m.RenewNumber, err)
		}
	})
}

// A removal that names what was shown renews only those connections.
func TestOnlyTheConnectionsSeenAreRenewed(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		ctx := context.Background()
		now := time.Now().UTC()
		since := now.Add(-time.Minute)
		for id := int64(1); id <= 4; id++ {
			mustCreate(t, db, &model.Machine{ID: id, UserID: 5, TokenHash: fmt.Sprint("old", id)})
			if err := r.RecordMachineConnection(ctx, id, "10.0.0.1", "a", time.Now(), since, since); err != nil {
				t.Fatal(err)
			}
		}
		mustCreate(t, db, &model.Machine{ID: 5, UserID: 6, TokenHash: "old5"})
		if err := r.RecordMachineConnection(ctx, 5, "10.0.0.1", "a", time.Now(), since, since); err != nil {
			t.Fatal(err)
		}
		// As a list gives it, and reads it back.
		made := func(id, user int64) time.Time {
			t.Helper()
			m, err := r.GetMachine(ctx, id, user)
			if err != nil || m.ConnectedAt == nil {
				t.Fatal(m, err)
			}
			at, err := time.Parse(time.RFC3339Nano, m.ConnectedAt.Format(time.RFC3339Nano))
			if err != nil {
				t.Fatal(err)
			}
			return at
		}
		// The second has connected again since it was shown, the third was not
		// shown, and the last is another account's.
		seen := []Connection{{1, made(1, 5)}, {2, made(2, 5)}, {4, made(4, 5)}, {5, made(5, 6)}}
		time.Sleep(2 * time.Millisecond)
		if err := r.RecordMachineConnection(ctx, 2, "10.0.0.1", "a", time.Now(), since, since); err != nil {
			t.Fatal(err)
		}
		// Today's rules hold for one that was shown too.
		db.Model(&model.Machine{}).Where("id = 4").UpdateColumn("contested_at", now)
		renewed := func() []int64 {
			t.Helper()
			var ids []int64
			if err := db.Model(&model.Machine{}).Where("renew_number > 0").Order("id").Pluck("id", &ids).Error; err != nil {
				t.Fatal(err)
			}
			return ids
		}
		raise := func(seen []Connection) int64 {
			t.Helper()
			var n int64
			err := db.Transaction(func(tx *gorm.DB) (err error) {
				n, err = RaiseAgentTokenNumberSeenIn(tx, 5, since, since, []int64{3}, seen)
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			return n
		}
		if n := raise(seen); n != 1 || !slices.Equal(renewed(), []int64{1}) {
			t.Errorf("number %d, renewed %v", n, renewed())
		}
		db.Model(&model.Machine{}).Where("1 = 1").UpdateColumn("renew_number", 0)
		if n := raise(nil); n != 2 || len(renewed()) != 0 {
			t.Errorf("number %d, renewed %v with nothing shown", n, renewed())
		}
		// Shown and asked about: it asks. Outside a transaction of the caller's.
		db.Model(&model.Machine{}).Where("user_id = 5").UpdateColumn("token_number", 2)
		// More than one statement can name.
		many := []Connection{{1, made(1, 5)}}
		for id := int64(100); id < 1600; id++ {
			many = append(many, Connection{id, now})
		}
		n, err := r.RaiseAgentTokenNumberSeen(ctx, 5, since, since, []int64{1}, append(many, Connection{3, made(3, 5)}))
		if err != nil || n != 3 || !slices.Equal(renewed(), []int64{3}) {
			t.Errorf("number %d, renewed %v, %v", n, renewed(), err)
		}
	})
}

// A connection that closes late takes back only what it wrote itself.
func TestASlowReleaseLeavesTheNewConnection(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		ctx := t.Context()
		mustCreate(t, db, &model.Machine{ID: 1, UserID: 5, TokenHash: "t"})
		first := time.Now().UTC().Truncate(time.Microsecond)
		second := first.Add(time.Microsecond)
		for _, at := range []time.Time{first, second} {
			if err := r.RecordMachineConnection(ctx, 1, "10.0.0.1", "a", at, at, at); err != nil {
				t.Fatal(err)
			}
		}
		release := func(since time.Time) model.Machine {
			t.Helper()
			if err := r.ReleaseMachine(ctx, 1, "a", since); err != nil {
				t.Fatal(err)
			}
			m, err := r.GetMachine(ctx, 1, 5)
			if err != nil {
				t.Fatal(err)
			}
			return m
		}
		if m := release(first); m.InstanceID != "a" || m.ConnectedAt == nil || !m.ConnectedAt.Equal(second) {
			t.Errorf("the first one's release: %q, %v", m.InstanceID, m.ConnectedAt)
		}
		if m := release(second); m.InstanceID != "" || m.ConnectedAt != nil {
			t.Errorf("its own: %q, %v", m.InstanceID, m.ConnectedAt)
		}
	})
}

// A beat writes its server, address and time together. A held connection's
// leaves a row that another server, heard from lately, is named in: its address
// is the one the account's person is asked about.
func TestAHeartbeatNamesOneConnection(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		ctx := t.Context()
		now := time.Now().UTC().Truncate(time.Microsecond)
		heard := now.Add(-time.Minute)
		real, stolen := now.Add(-2*time.Second), now.Add(-time.Second)
		mustCreate(t, db, &model.Machine{ID: 1, UserID: 5, TokenHash: "t"})
		if err := r.RecordMachineConnection(ctx, 1, "10.0.0.1", "b", real, heard, heard); err != nil {
			t.Fatal(err)
		}
		row := func() model.Machine {
			t.Helper()
			m, err := r.GetMachine(ctx, 1, 5)
			if err != nil {
				t.Fatal(err)
			}
			return m
		}
		beat := func(from, instance string, since time.Time, held bool, at time.Time) {
			t.Helper()
			if err := r.TouchMachine(ctx, 1, from, since, held, at, at.Add(-time.Minute), instance); err != nil {
				t.Fatal(err)
			}
		}
		names := func(what, instance, from string, since time.Time) {
			t.Helper()
			if m := row(); m.InstanceID != instance || m.ConnectedFrom != from || m.ConnectedAt == nil || !m.ConnectedAt.Equal(since) {
				t.Errorf("%s: %q, %q, %v", what, m.InstanceID, m.ConnectedFrom, m.ConnectedAt)
			}
		}
		seen := *row().LastSeenAt
		beat("192.0.2.66", "a", stolen, true, time.Now())
		names("a held copy's beat", "b", "10.0.0.1", real)
		if m := row(); !m.LastSeenAt.Equal(seen) || m.ContestedAt == nil {
			t.Errorf("a held copy's beat: seen %v, then %v, contested %v", seen, m.LastSeenAt, m.ContestedAt)
		}
		// A copy that connects takes the row, and the one let in takes it back.
		if err := r.RecordMachineConnection(ctx, 1, "192.0.2.66", "a", stolen, heard, heard); err != nil {
			t.Fatal(err)
		}
		beat("10.0.0.1", "b", real, false, time.Now())
		names("the let in one's beat", "b", "10.0.0.1", real)
		// A held machine long silent elsewhere can still be asked about.
		beat("192.0.2.66", "a", stolen, true, time.Now().Add(2*time.Minute))
		names("a held beat after a silence", "a", "192.0.2.66", stolen)
		// Two connects to one server, the earlier one kept: its beat names it.
		beat("10.0.0.2", "a", real, false, time.Now())
		names("the kept one's beat", "a", "10.0.0.2", real)
		beat("10.0.0.3", "a", stolen, true, time.Now())
		names("a held beat of the same server", "a", "10.0.0.3", stolen)
		if err := r.ReleaseMachine(ctx, 1, "a", stolen); err != nil {
			t.Fatal(err)
		}
		beat("10.0.0.1", "b", real, true, time.Now())
		names("a held beat on a row that names nobody", "b", "10.0.0.1", real)
	})
}
