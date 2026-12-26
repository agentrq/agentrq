// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"gorm.io/gorm"
)

// The resets since a moment are the same ones in whatever zone it is given.
func TestIDResetsSinceAMomentInAnyZone(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		if err := db.AutoMigrate(&model.AccountIDReset{}, &model.WorkspaceIDReset{}); err != nil {
			t.Fatal(err)
		}
		at := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
		if err := db.Create(&model.AccountIDReset{OldID: 7, NewID: 1, ResetAt: at}).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&model.WorkspaceIDReset{OldID: 8, NewID: 9, UserID: 1, ResetAt: at}).Error; err != nil {
			t.Fatal(err)
		}
		for _, hours := range []int{-5, 0, 3} {
			zone := time.FixedZone("", hours*3600)
			for since, want := range map[time.Time]int{at.Add(-time.Hour): 1, at: 1, at.Add(time.Hour): 0} {
				accounts, err := r.ListAccountIDResets(context.Background(), since.In(zone))
				if err != nil || len(accounts) != want {
					t.Errorf("accounts since %s: %v, %v, want %d", since.In(zone), accounts, err, want)
				}
				workspaces, err := r.ListWorkspaceIDResets(context.Background(), since.In(zone))
				if err != nil || len(workspaces) != want {
					t.Errorf("workspaces since %s: %v, %v, want %d", since.In(zone), workspaces, err, want)
				}
			}
		}
	})
}
