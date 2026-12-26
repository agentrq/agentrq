// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// Every kind an add-on is asked about has its table, and an object is its own
// account's alone.
func TestHasObject(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	rows := map[addon.ObjectType]any{
		addon.ObjectWorkspace:        &model.Workspace{ID: 1, UserID: 5},
		addon.ObjectMachine:          &model.Machine{ID: 1, UserID: 5},
		addon.ObjectPano:             &model.PanoDoc{ID: 1, UserID: 5, ExpiresAt: now.Add(time.Hour)},
		addon.ObjectSkill:            &model.Skill{ID: 1, UserID: 5},
		addon.ObjectEvent:            &model.Event{ID: 1, UserID: 5},
		addon.ObjectWorkflow:         &model.Workflow{ID: 1, UserID: 5},
		addon.ObjectHook:             &model.Hook{ID: 1, UserID: 5},
		addon.ObjectHookRegistration: &model.HookRegistration{ID: 1, UserID: 5},
	}
	r := New(&mockDB{db: db})
	for _, kind := range addon.ObjectTypes() {
		row, ok := rows[kind]
		if !ok {
			t.Errorf("no row of %q", kind)
			continue
		}
		if _, err := r.HasObject(t.Context(), kind, 1, 5, now); err == nil {
			t.Errorf("%s: no error without its table", kind)
		}
		if err := db.AutoMigrate(row); err != nil {
			t.Fatal(err)
		}
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
		for who, want := range map[[2]int64]bool{{1, 5}: true, {1, 6}: false, {2, 5}: false} {
			if got, err := r.HasObject(t.Context(), kind, who[0], who[1], now); err != nil || got != want {
				t.Errorf("%s %d of account %d: %v %v", kind, who[0], who[1], got, err)
			}
		}
	}
	if got, err := r.HasObject(t.Context(), addon.ObjectPano, 1, 5, now.Add(2*time.Hour)); err != nil || got {
		t.Errorf("an expired doc: %v %v", got, err)
	}
	if _, err := r.HasObject(t.Context(), "board", 1, 5, now); err == nil {
		t.Error("a kind with no table is no error")
	}
}
