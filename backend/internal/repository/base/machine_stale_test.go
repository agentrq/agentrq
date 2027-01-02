// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// Fingerprints of two secrets under one encryption key, the first of them
// under another, and the second under that one too.
const (
	formerKey     = "aaaaaaaa1111111111111111"
	newKey        = "aaaaaaaa2222222222222222"
	formerRekeyed = "bbbbbbbb3333333333333333"
	newRekeyed    = "bbbbbbbb4444444444444444"
)

// Only a machine's own account's agents with the key of another secret are
// stale, and a session with no key gets the one stored now.
func TestStaleSessions(t *testing.T) {
	db, repo := machineDB(t)
	ctx := context.Background()
	now := time.Now().UTC()
	recent, old := now.Add(-time.Minute), now.Add(-2*time.Hour)
	rows := []model.Session{
		{ID: 1, MachineID: 7, UserID: 5, Status: "running", Kind: "claude-code"},
		{ID: 2, MachineID: 7, UserID: 5, Status: "running", Kind: "claude-code", TokenKey: newKey},
		{ID: 3, MachineID: 7, UserID: 5, Status: "away", Kind: "claude-code", TokenKey: formerKey},
		{ID: 4, MachineID: 7, UserID: 5, Status: "running", Kind: model.SessionKindACPLogin, TokenKey: formerKey},
		{ID: 5, MachineID: 8, UserID: 5, Status: "running", Kind: "claude-code", TokenKey: formerKey},
		{ID: 6, MachineID: 7, UserID: 5, Status: "running", Kind: "acp-gateway"},
		{ID: 7, MachineID: 7, UserID: 5, Status: "starting", Kind: "claude-code", TokenKey: formerKey},
		{ID: 8, MachineID: 7, UserID: 5, Status: "away", Kind: "claude-code", TokenKey: formerKey, RestartAt: &recent},
		{ID: 9, MachineID: 7, UserID: 5, Status: "away", Kind: "claude-code", TokenKey: formerKey, RestartAt: &old},
		{ID: 10, MachineID: 7, UserID: 6, Status: "running", Kind: "claude-code", TokenKey: formerKey},
	}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	// As the column is on a row from before it was there.
	if err := db.Exec("UPDATE sessions SET token_key = NULL WHERE id = ?", 6).Error; err != nil {
		t.Fatal(err)
	}
	stale := func() []int64 {
		t.Helper()
		got, err := repo.StaleSessions(ctx, 7, 5, newKey, now.Add(-time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		var ids []int64
		for _, s := range got {
			ids = append(ids, s.ID)
		}
		return ids
	}
	if got := stale(); !reflect.DeepEqual(got, []int64{7, 8}) {
		t.Errorf("before the keys are filled: %v", got)
	}
	if err := repo.FillSessionTokenKeys(ctx, formerKey, ""); err != nil {
		t.Fatal(err)
	}
	if got := stale(); !reflect.DeepEqual(got, []int64{1, 6, 7, 8}) {
		t.Errorf("stale: %v", got)
	}

	// Another account's first: the mark is never taken off.
	for _, asked := range []struct {
		user int64
		want bool
	}{{6, false}, {5, true}} {
		if err := repo.RecordStopAsked(ctx, 1, asked.user); err != nil {
			t.Fatal(err)
		}
		if s, err := repo.GetSession(ctx, 1, 5); err != nil || s.StopAsked != asked.want {
			t.Errorf("asked by account %d: %+v, %v", asked.user, s.StopAsked, err)
		}
	}
}

// Another encryption key changes every fingerprint and replaces no secret: no
// agent is stale for it, one waiting to be started again still is, and a
// secret replaced afterwards is noticed.
func TestStaleSessionsAfterTheEncryptionKeyChanged(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, repo Repository) {
		ctx := context.Background()
		if err := db.AutoMigrate(&model.Session{}, &model.AccountMove{}); err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC()
		rows := []model.Session{
			{ID: 1, MachineID: 7, UserID: 5, Status: "running", Kind: "claude-code", TokenKey: formerKey},
			{ID: 2, MachineID: 7, UserID: 5, Status: "starting", Kind: "claude-code", TokenKey: newKey},
			{ID: 3, MachineID: 7, UserID: 5, Status: "away", Kind: "claude-code", TokenKey: formerKey, RestartAt: &now},
		}
		if err := db.Create(&rows).Error; err != nil {
			t.Fatal(err)
		}
		stale := func(key string) []int64 {
			t.Helper()
			got, err := repo.StaleSessions(ctx, 7, 5, key, now.Add(-time.Hour))
			if err != nil {
				t.Fatal(err)
			}
			var ids []int64
			for _, s := range got {
				ids = append(ids, s.ID)
			}
			return ids
		}
		if got := stale(newRekeyed); !reflect.DeepEqual(got, []int64{3}) {
			t.Errorf("compared across encryption keys: %v", got)
		}
		if err := repo.FillSessionTokenKeys(ctx, newRekeyed, ""); err != nil {
			t.Fatal(err)
		}
		if got := stale(newRekeyed); !reflect.DeepEqual(got, []int64{3}) {
			t.Errorf("stale once the keys are filled: %v", got)
		}
		if got := stale(formerRekeyed); !reflect.DeepEqual(got, []int64{1, 2, 3}) {
			t.Errorf("stale once the secret is replaced too: %v", got)
		}
	})
}

// With the former encryption key at hand, a secret replaced in the same restart
// is noticed too, however often the server starts.
func TestStaleSessionsAfterTheEncryptionKeyAndTheSecretChanged(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, repo Repository) {
		ctx := context.Background()
		if err := db.AutoMigrate(&model.Session{}, &model.AccountMove{}); err != nil {
			t.Fatal(err)
		}
		var rows []model.Session
		// The last two were made after somebody left the account.
		for i, key := range []string{formerKey, newKey, "", "cccccccc5555555555555555", formerKey + ".2", newKey + ".2"} {
			rows = append(rows, model.Session{ID: int64(i + 1), MachineID: 7, UserID: 5, Status: "running", Kind: "claude-code", TokenKey: key})
		}
		if err := db.Create(&rows).Error; err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if err := repo.FillSessionTokenKeys(ctx, newRekeyed, newKey); err != nil {
				t.Fatal(err)
			}
			got, err := repo.StaleSessions(ctx, 7, 5, newRekeyed, time.Now())
			if err != nil || len(got) != 3 || got[0].ID != 1 || got[1].ID != 5 || got[2].ID != 6 {
				t.Errorf("stale: %+v, %v", got, err)
			}
			// A rekey keeps the number each was made under.
			got, err = repo.StaleSessions(ctx, 7, 5, newRekeyed+".2", time.Now())
			if err != nil || slices.ContainsFunc(got, func(s model.Session) bool { return s.ID == 6 }) {
				t.Errorf("the one made under the number: %+v, %v", got, err)
			}
		}
		if err := db.Migrator().DropTable(&model.Session{}); err != nil {
			t.Fatal(err)
		}
		if err := repo.FillSessionTokenKeys(ctx, newRekeyed, newKey); err == nil {
			t.Error("filled without a table")
		}
	})
}

// A kept session is away, so a release that knows nothing of it forgets it: it
// is shown nowhere, outlives the machine's next report, and is never resumed.
func TestSessionKeptForRestart(t *testing.T) {
	db, repo := machineDB(t)
	ctx := context.Background()
	rows := []model.Session{
		{ID: 1, MachineID: 7, UserID: 5, WorkspaceID: 30, Status: "running", Kind: "claude-code"},
		{ID: 2, MachineID: 7, UserID: 5, WorkspaceID: 30, Status: "running", Kind: "claude-code"},
	}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	first, code := time.Now().UTC().Add(-time.Minute).Truncate(time.Second), 3
	if err := repo.KeepSessionForRestart(ctx, 1, 8, nil, first, false); err != nil {
		t.Fatal(err)
	}
	if s, _ := repo.GetSession(ctx, 1, 5); s.RestartAt != nil {
		t.Error("another machine kept it")
	}
	if err := repo.KeepSessionForRestart(ctx, 1, 7, &code, first, true); err != nil {
		t.Fatal(err)
	}
	if err := repo.KeepSessionForRestart(ctx, 1, 7, nil, first.Add(time.Minute), false); err != nil {
		t.Fatal(err)
	}
	s, err := repo.GetSession(ctx, 1, 5)
	if err != nil || s.Status != "away" || s.RestartAt == nil || !s.RestartAt.Equal(first) || s.ExitCode == nil || *s.ExitCode != 3 || !s.Restored {
		t.Errorf("kept as %+v, %v", s, err)
	}
	if shown, err := repo.ListSessionsByMachine(ctx, 7, 5); err != nil || len(shown) != 1 {
		t.Errorf("the machine shows %+v, %v", shown, err)
	}
	if moved, err := repo.ResumeSession(ctx, 1, 7); err != nil || moved {
		t.Errorf("resumed: %v, %v", moved, err)
	}
	if err := repo.ReconcileSessions(ctx, 7, []int64{2}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if waiting, err := repo.RestartingSessions(ctx, 30, 5); err != nil || len(waiting) != 1 || waiting[0].ID != 1 {
		t.Errorf("waiting: %+v, %v", waiting, err)
	}
	if waiting, err := repo.RestartingSessions(ctx, 30, 6); err != nil || len(waiting) != 0 {
		t.Errorf("another account's: %+v, %v", waiting, err)
	}
	// Only a kept one is deleted as started again.
	for _, id := range []int64{1, 2} {
		if err := repo.DeleteSessionStartedAgain(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := repo.GetSession(ctx, 1, 5); !errors.Is(err, ErrNotFound) {
		t.Errorf("still there: %v", err)
	}
	if _, err := repo.GetSession(ctx, 2, 5); err != nil {
		t.Errorf("a running one went: %v", err)
	}
}

// Of several instances asking at once one starts the agent, until its claim
// runs out or is given up.
func TestClaimRestart(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, repo Repository) {
		claimRestart(t, db, repo)
	})
}

func claimRestart(t *testing.T, db *gorm.DB, repo Repository) {
	ctx := context.Background()
	if err := db.AutoMigrate(&model.Session{}, &model.AccountMove{}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	rows := []model.Session{
		{ID: 1, MachineID: 7, UserID: 5, Status: "away", Kind: "claude-code", RestartAt: &now},
		{ID: 2, MachineID: 7, UserID: 5, Status: "running", Kind: "claude-code"},
	}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	claim := func(id int64, holder string, at time.Time) bool {
		held, err := repo.ClaimRestart(ctx, id, holder, at, at.Add(time.Minute))
		if err != nil {
			t.Error(err)
		}
		return held
	}
	var wg sync.WaitGroup
	var held atomic.Int32
	for i := range 8 {
		wg.Go(func() {
			if claim(1, "instance-"+strconv.Itoa(i), now) {
				held.Add(1)
			}
		})
	}
	wg.Wait()
	if held.Load() != 1 {
		t.Fatalf("%d instances have it", held.Load())
	}
	if err := repo.ReleaseRestart(ctx, 1, "nobody"); err != nil {
		t.Fatal(err)
	}
	if claim(1, "late", now.Add(30*time.Second)) {
		t.Error("taken while held")
	}
	if !claim(1, "late", now.Add(2*time.Minute)) || !claim(1, "late", now.Add(2*time.Minute)) {
		t.Error("a claim that ran out is not taken, or not renewed")
	}
	if err := repo.ReleaseRestart(ctx, 1, "late"); err != nil {
		t.Fatal(err)
	}
	if !claim(1, "next", now) {
		t.Error("a claim given up is not taken")
	}
	if claim(2, "next", now) || claim(3, "next", now) {
		t.Error("claimed one that is not waiting")
	}

	// A person's stop wins, over the claim held and over an end kept after it.
	if err := repo.RecordStopAsked(ctx, 1, 5); err != nil {
		t.Fatal(err)
	}
	if s, err := repo.GetSession(ctx, 1, 5); err != nil || s.RestartAt != nil {
		t.Errorf("still to start: %+v, %v", s.RestartAt, err)
	}
	if err := repo.KeepSessionForRestart(ctx, 1, 7, nil, now, false); err != nil {
		t.Fatal(err)
	}
	if s, err := repo.GetSession(ctx, 1, 5); err != nil || s.RestartAt != nil || s.Status != "away" {
		t.Errorf("kept to start again: %q %v, %v", s.Status, s.RestartAt, err)
	}
	if claim(1, "next", now) {
		t.Error("claimed one a person stopped")
	}
	// Nor is one marked since it was read.
	if err := db.Model(&model.Session{}).Where("id = ?", 1).UpdateColumn("restart_at", now).Error; err != nil {
		t.Fatal(err)
	}
	if claim(1, "next", now) {
		t.Error("claimed one a person stopped")
	}
}
