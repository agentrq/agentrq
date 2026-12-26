// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// Only a machine's running agents with the key of another secret are stale,
// and a session with no key gets the one stored now.
func TestStaleSessions(t *testing.T) {
	db, repo := machineDB(t)
	ctx := context.Background()
	rows := []model.Session{
		{ID: 1, MachineID: 7, UserID: 5, Status: "running", Kind: "claude-code"},
		{ID: 2, MachineID: 7, UserID: 5, Status: "running", Kind: "claude-code", TokenKey: "new"},
		{ID: 3, MachineID: 7, UserID: 5, Status: "away", Kind: "claude-code", TokenKey: "former"},
		{ID: 4, MachineID: 7, UserID: 5, Status: "running", Kind: model.SessionKindACPLogin, TokenKey: "former"},
		{ID: 5, MachineID: 8, UserID: 5, Status: "running", Kind: "claude-code", TokenKey: "former"},
		{ID: 6, MachineID: 7, UserID: 5, Status: "running", Kind: "acp-gateway"},
		{ID: 7, MachineID: 7, UserID: 5, Status: "starting", Kind: "claude-code", TokenKey: "former"},
		{ID: 8, MachineID: 7, UserID: 5, Status: "again", Kind: "claude-code", TokenKey: "former"},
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
		got, err := repo.StaleSessions(ctx, 7, "new")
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
	if err := repo.FillSessionTokenKeys(ctx, "former"); err != nil {
		t.Fatal(err)
	}
	if got := stale(); !reflect.DeepEqual(got, []int64{1, 6, 7, 8}) {
		t.Errorf("stale: %v", got)
	}

	// One about to be started again runs nowhere, and goes once it is.
	if shown, err := repo.ListSessionsByMachine(ctx, 7, 5); err != nil || slices.ContainsFunc(shown, func(s model.Session) bool { return s.ID == 8 }) {
		t.Errorf("the machine shows %+v, %v", shown, err)
	}
	for _, id := range []int64{7, 8} {
		if err := repo.DeleteSessionStartedAgain(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	if got := stale(); !reflect.DeepEqual(got, []int64{1, 6, 7}) {
		t.Errorf("left: %v", got)
	}

	for user, want := range map[int64]bool{6: false, 5: true} {
		if err := repo.RecordStopAsked(ctx, 1, user); err != nil {
			t.Fatal(err)
		}
		if s, err := repo.GetSession(ctx, 1, 5); err != nil || s.StopAsked != want {
			t.Errorf("asked by account %d: %+v, %v", user, s.StopAsked, err)
		}
	}
}
