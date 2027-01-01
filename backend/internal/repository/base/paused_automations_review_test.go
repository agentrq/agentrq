// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"slices"
	"testing"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/attribution"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// An agent at work on a task whose maker has left and whom somebody who stays
// changed last saves the workflow's text with nothing changed.
func TestReadUnchangedStepsRunOn(t *testing.T) {
	for name, changed := range map[string]int64{"changed by one who stays": pauseStays, "changed by nobody known": 0} {
		t.Run(name, func(t *testing.T) {
			automationDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
				mustCreate(t, db, &model.Task{ID: 900, UserID: pauseAccount, WorkspaceID: 10, Assignee: "agent", Status: "ongoing", MadeForUserID: pauseLeaver, ChangedForUserID: changed},
					&model.WorkflowStep{ID: 1, UserID: pauseAccount, WorkflowID: autoWorkflow, EventID: autoEvent, WorkspaceID: 11, Title: "t", MadeForUserID: changed, ChangedForUserID: changed})
				if _, err := PauseTasksOf(db, pauseAccount, pauseLeaver, dbT0); err != nil {
					t.Fatal(err)
				}
				if got := pausedIDs(t, db); got != nil {
					t.Fatalf("paused before the save: %v", got)
				}
				ctx := attribution.WithWorkspace(t.Context(), 10)
				if _, err := r.ReplaceWorkflow(ctx, model.Workflow{ID: autoWorkflow, UserID: pauseAccount, Name: "w"},
					[]model.WorkflowStep{{ID: 2, UserID: pauseAccount, WorkflowID: autoWorkflow, EventID: autoEvent, WorkspaceID: 11, Title: "t"}}, nil); err != nil {
					t.Fatal(err)
				}
				if got := pausedIDs(t, db); got != nil {
					t.Errorf("an unchanged step was paused: %+v", automationsOf(t, db))
				}
			})
		})
	}
}

// Somebody left, then deleted their own account.
func TestReadALeaverWhoDeletedTheirAccountCounts(t *testing.T) {
	forEachKept(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		mustCreate(t, db, &model.User{ID: pauseLeaver, Email: "l@example.com"}, &model.User{ID: pauseAccount, Email: "a@example.com"})
		seedAutomations(t, db)
		if _, err := PauseTasksOf(db, pauseAccount, pauseLeaver, dbT0); err != nil {
			t.Fatal(err)
		}
		before, _ := r.ListLeavers(t.Context(), pauseAccount)
		if err := r.DeleteAccount(t.Context(), pauseLeaver, dbT0); err != nil {
			t.Fatal(err)
		}
		if _, err := r.ClearDeletedAccount(t.Context(), pauseLeaver, dbT0); err != nil {
			t.Fatal(err)
		}
		// Somebody still left, but nobody is named any more.
		if after, err := r.ListLeavers(t.Context(), pauseAccount); !slices.Equal(after, []int64{0}) || err != nil {
			t.Errorf("leavers %v before they deleted their account, %v after, %v", before, after, err)
		}
	})
}
