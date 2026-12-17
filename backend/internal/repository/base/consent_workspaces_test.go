// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"gorm.io/gorm"
)

func TestListWorkspacesByActivity(t *testing.T) {
	forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		if err := db.AutoMigrate(&model.Task{}); err != nil {
			t.Fatal(err)
		}
		at := func(h int) time.Time { return teamT0.Add(time.Duration(h) * time.Hour) }
		archived := at(9)
		for _, row := range []any{
			&model.Workspace{ID: 901, UserID: 90, Name: "old, busy now", CreatedAt: at(1)},
			&model.Workspace{ID: 902, UserID: 90, Name: "newest, no task", CreatedAt: at(5)},
			&model.Workspace{ID: 903, UserID: 90, Name: "old task", CreatedAt: at(2)},
			&model.Workspace{ID: 904, UserID: 90, Name: "archived", CreatedAt: at(8), ArchivedAt: &archived},
			&model.Workspace{ID: 905, UserID: 91, Name: "somebody else's", CreatedAt: at(8)},
			&model.Task{ID: 9011, WorkspaceID: 901, UserID: 90, CreatedAt: at(1), UpdatedAt: at(7)},
			&model.Task{ID: 9012, WorkspaceID: 901, UserID: 90, CreatedAt: at(3), UpdatedAt: at(3)},
			&model.Task{ID: 9031, WorkspaceID: 903, UserID: 90, CreatedAt: at(4), UpdatedAt: at(4)},
		} {
			if err := db.Create(row).Error; err != nil {
				t.Fatal(err)
			}
		}
		rows, err := r.ListWorkspacesByActivity(context.Background(), 90)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, w := range rows {
			got = append(got, fmt.Sprint(w.ID, " ", w.Name))
		}
		if want := []string{"901 old, busy now", "902 newest, no task", "903 old task"}; !reflect.DeepEqual(got, want) {
			t.Errorf("listed %q, want %q", got, want)
		}
	})
}

func TestListWorkspaceTeamNames(t *testing.T) {
	forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		seedTeamSkills(t, db)
		archived := teamT0
		// Alice's 100 goes into "ops" too, and has a fork; a second share
		// naming the fork itself must not list its team twice.
		for _, row := range []any{
			&model.Workspace{ID: 101, UserID: tsAlice, Name: "backend fork", ForkOfID: 100},
			&model.Workspace{ID: 102, UserID: tsAlice, Name: "unshared"},
			&model.Workspace{ID: 103, UserID: tsAlice, Name: "archived fork", ForkOfID: 100, ArchivedAt: &archived},
			&model.TeamWorkspace{ID: 61, TeamID: 2, Name: "backend", NameKey: "backend", Version: 1},
			&model.WorkspaceShare{ID: 6, TeamID: 2, WorkspaceID: 100, UserID: tsAlice, TeamWorkspaceID: 61},
			&model.WorkspaceShare{ID: 7, TeamID: 2, WorkspaceID: 101, UserID: tsAlice, TeamWorkspaceID: 61},
		} {
			if err := db.Create(row).Error; err != nil {
				t.Fatal(err)
			}
		}
		rows, err := r.ListWorkspaceTeamNames(context.Background(), tsAlice)
		if err != nil {
			t.Fatal(err)
		}
		got := map[int64][]int64{}
		for _, row := range rows {
			if row.TeamName == "" {
				t.Errorf("%+v has no team name", row)
			}
			got[row.WorkspaceID] = append(got[row.WorkspaceID], row.TeamID)
		}
		for id := range got {
			if len(got[id]) != 2 {
				t.Errorf("workspace %d is in teams %v, want two", id, got[id])
			}
		}
		if len(got) != 2 || got[100] == nil || got[101] == nil {
			t.Errorf("listed %v, want Alice's 100 and its fork 101 only", got)
		}
	})
}
