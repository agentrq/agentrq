// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamrepo

import (
	"context"
	"errors"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
)

// A start is never recorded until the first is; then the latest start
// recorded is the one read, and an earlier one leaves it.
func TestTheLastStart(t *testing.T) {
	forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r *Repo) {
		ctx := context.Background()
		if at, started, err := r.LastStart(ctx); started || !at.IsZero() || err != nil {
			t.Fatalf("before any start: %v %v %v", at, started, err)
		}
		for _, at := range []time.Time{teamT0, teamT0.Add(time.Hour), teamT0} {
			if err := r.MarkStart(ctx, at); err != nil {
				t.Fatal(err)
			}
		}
		if at, started, err := r.LastStart(ctx); !started || !at.Equal(teamT0.Add(time.Hour)) || err != nil {
			t.Errorf("after the starts: %v %v %v", at, started, err)
		}
	})
}

// Reading or recording a start, or moving the team rows by the resets,
// fails with its statement; a failed move moves none of them.
func TestStartsFailWithTheirStatements(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name, kind, table string
		run               func(r *Repo) error
	}{
		{"reading the last start", "query", "addon_teams_starts", func(r *Repo) error {
			_, _, err := r.LastStart(ctx)
			return err
		}},
		{"recording a start", "create", "addon_teams_starts", func(r *Repo) error { return r.MarkStart(ctx, teamT0) }},
		{"moving the team rows", "update", "addon_teams_memory_exclusions", func(r *Repo) error {
			return r.MoveWorkspaceIDs(ctx, []addon.WorkspaceIDReset{{OldID: 100, NewID: 101, UserID: 10}})
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r *Repo) {
				if err := db.Create(&teammodel.WorkspaceShare{ID: 1, TeamID: 1, WorkspaceID: 100, UserID: 10}).Error; err != nil {
					t.Fatal(err)
				}
				failTeamStatement(t, db, c.kind, c.table, 0)
				if err := c.run(r); !errors.Is(err, errTeamDB) {
					t.Errorf("failing %s %s gave %v", c.kind, c.table, err)
				}
				if countTeamRows(db, &teammodel.WorkspaceShare{}, "workspace_id = 100") != 1 {
					t.Error("a failed move moved the share")
				}
			})
		})
	}
}
