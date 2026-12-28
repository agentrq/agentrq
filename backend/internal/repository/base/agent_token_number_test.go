// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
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
		mustCreate(t, db, &model.Machine{ID: 9, UserID: 5, TokenHash: "old", Enabled: true}, &model.Machine{ID: 10, UserID: 5, TokenHash: "other", Enabled: true})
		if err := r.SetNextMachineToken(ctx, 9, "new", 3); err != nil {
			t.Fatal(err)
		}
		for _, hash := range []string{"old", "new"} {
			if m, err := r.GetMachineByTokenHash(ctx, hash); err != nil || m.ID != 9 || m.TokenNumber != 0 {
				t.Errorf("%s while it waits: %+v, %v", hash, m, err)
			}
		}
		// Not the one that waits: nothing changes.
		if err := r.PromoteMachineToken(ctx, 9, "stray"); err != nil {
			t.Fatal(err)
		}
		if err := r.PromoteMachineToken(ctx, 9, "new"); err != nil {
			t.Fatal(err)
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
		if err := r.RecordMachineConnection(ctx, 5, "192.0.2.9", "a", now); err != nil {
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
			if ok, err := r.ConfirmMachine(ctx, tc.id, tc.user, tc.from, 2); err != nil || ok != tc.want {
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
		if err := r.RecordMachineConnection(ctx, 1, "10.0.0.1", "a", now); err != nil {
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
			{"a", now, true, false}, {"a", now, false, false},
			{"b", now, true, true}, {"b", now, false, true},
			{"b", old, true, false}, {"b", old, false, false},
			{"", now, true, false}, {"", now, false, false},
		} {
			id := int64(i + 1)
			mustCreate(t, db, &model.Machine{ID: id, UserID: 5, InstanceID: tc.held, LastSeenAt: &tc.heard, TokenHash: strconv.Itoa(i)})
			var err error
			if tc.connects {
				err = r.RecordMachineConnection(ctx, id, "10.0.0.1", "a", since)
			} else {
				err = r.TouchMachine(ctx, id, now, since, "a")
			}
			if m, gerr := r.GetMachine(ctx, id, 5); err != nil || gerr != nil || (m.ContestedAt != nil) != tc.contested {
				t.Errorf("%+v: contested %v, %v %v", tc, m.ContestedAt, err, gerr)
			}
		}
	})
}
