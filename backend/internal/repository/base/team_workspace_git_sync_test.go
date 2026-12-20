// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// teamSync is a git sync of the team workspace tw, set by user.
func teamSync(id, teamID, tw, user int64, repo string) model.TeamWorkspaceGitSync {
	return model.TeamWorkspaceGitSync{ID: id, CreatedAt: teamT0, UpdatedAt: teamT0, TeamID: teamID, TeamWorkspaceID: tw, UserID: user, Provider: "github", Repo: repo, Branch: "agentrq"}
}

// Any member sets, reads and stops a team workspace's sync, from the team's
// version, and each change is in the team's log; nobody outside reaches it.
func TestATeamWorkspacesGitSync(t *testing.T) {
	forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		seedTeamSkills(t, db)
		ctx := context.Background()

		if row, err := r.GetTeamWorkspaceGitSync(ctx, tsBob, 1, tsBackend); err != nil || row != nil {
			t.Fatalf("backend before a sync reads %+v (%v), want none", row, err)
		}
		if _, err := r.GetTeamWorkspaceGitSync(ctx, tsCarol, 1, tsBackend); !errors.Is(err, ErrNotFound) {
			t.Errorf("Carol, in another team, reads backend's sync: %v", err)
		}

		a := act()
		next, err := r.SaveTeamWorkspaceGitSync(ctx, teamSync(1, 1, tsBackend, tsAlice, "acme/skills"), 1, a)
		if err != nil || next != 2 {
			t.Fatalf("Alice saving backend's sync answered %d (%v)", next, err)
		}
		var logged model.TeamManagementActivity
		db.Where("id = ?", a.ID).First(&logged)
		if logged.Action != model.TeamActivityTeamWorkspaceGitSync || logged.ActorUserID != tsAlice ||
			logged.Details != `{"branch":"agentrq","name":"backend","provider":"github","repo":"acme/skills"}` {
			t.Errorf("the change was recorded as %+v", logged)
		}
		if _, err := r.SaveTeamWorkspaceGitSync(ctx, teamSync(2, 1, tsBackend, tsBob, "bob/skills"), 1, act()); !isConflict(err, 2) {
			t.Errorf("a save from a replaced version answered %v", err)
		}

		// A push's record, then Bob's save replaces the target and forgets it.
		row, _ := r.GetTeamWorkspaceGitSync(ctx, tsBob, 1, tsBackend)
		row.Digest, row.LastCommit, row.LastError = "d1", "c1", "boom"
		if err := r.RecordTeamWorkspaceGitSync(ctx, *row); err != nil {
			t.Fatal(err)
		}
		if got, _ := r.GetTeamWorkspaceGitSync(ctx, tsAlice, 1, tsBackend); got.Digest != "d1" || got.LastCommit != "c1" || got.LastError != "boom" {
			t.Errorf("the push was recorded as %+v", got)
		}
		if next, err = r.SaveTeamWorkspaceGitSync(ctx, teamSync(3, 1, tsBackend, tsBob, "bob/skills"), 2, act()); err != nil || next != 3 {
			t.Fatalf("Bob's save answered %d (%v)", next, err)
		}
		got, _ := r.GetTeamWorkspaceGitSync(ctx, tsAlice, 1, tsBackend)
		if got.UserID != tsBob || got.Repo != "bob/skills" || got.Digest != "" || got.LastError != "" || got.LastCommit != "" {
			t.Errorf("after Bob's save backend's sync is %+v", got)
		}
		if n := countTeamRows(db, &model.TeamWorkspaceGitSync{}, "team_workspace_id = ?", tsBackend); n != 1 {
			t.Errorf("backend has %d syncs, want one", n)
		}

		for what, c := range map[string]struct{ user, team, tw int64 }{
			"Carol, in another team":                {tsCarol, 1, tsBackend},
			"another team's workspace through mine": {tsAlice, 1, tsInfra},
		} {
			if _, err := r.SaveTeamWorkspaceGitSync(ctx, teamSync(9, c.team, c.tw, c.user, "x/y"), 3, act()); !errors.Is(err, ErrNotFound) {
				t.Errorf("%s saving answered %v, want not found", what, err)
			}
			if _, err := r.DeleteTeamWorkspaceGitSync(ctx, c.user, c.team, c.tw, 3, act()); !errors.Is(err, ErrNotFound) {
				t.Errorf("%s stopping answered %v, want not found", what, err)
			}
		}

		// The syncs a change reaches are those of the changer's teams.
		if _, err := r.SaveTeamWorkspaceGitSync(ctx, teamSync(4, 2, tsInfra, tsCarol, "ops/skills"), 1, act()); err != nil {
			t.Fatal(err)
		}
		for who, want := range map[int64]string{tsAlice: "[bob/skills]", tsCarol: "[ops/skills]", 99: "[]"} {
			rows, err := r.ListTeamWorkspaceGitSyncs(ctx, who)
			repos := []string{}
			for _, s := range rows {
				repos = append(repos, s.Repo)
			}
			if err != nil || fmt.Sprint(repos) != want {
				t.Errorf("%d's change reaches %v (%v), want %s", who, repos, err, want)
			}
		}

		if _, err := r.DeleteTeamWorkspaceGitSync(ctx, tsAlice, 1, tsBackend, 2, act()); !isConflict(err, 3) {
			t.Errorf("a stop from a replaced version answered %v", err)
		}
		a = act()
		if next, err = r.DeleteTeamWorkspaceGitSync(ctx, tsAlice, 1, tsBackend, 3, a); err != nil || next != 4 {
			t.Fatalf("Alice stopping backend's sync answered %d (%v)", next, err)
		}
		var stopped model.TeamManagementActivity
		db.Where("id = ?", a.ID).First(&stopped)
		if stopped.Action != model.TeamActivityTeamWorkspaceGitSync || stopped.Details != `{"branch":"","name":"backend","provider":"","repo":""}` {
			t.Errorf("the stop was recorded as %+v", stopped)
		}
		if _, err := r.DeleteTeamWorkspaceGitSync(ctx, tsAlice, 1, tsBackend, 4, act()); !errors.Is(err, ErrNotFound) || teamVersion(db, 1) != 4 {
			t.Errorf("stopping a stopped sync answered %v at version %d, want not found at 4", err, teamVersion(db, 1))
		}
	})
}

// A restart tries again each account whose last push failed, a team
// workspace's by the member it pushes as, once each.
func TestFailedGitSyncAccountsIncludeTeamWorkspaces(t *testing.T) {
	forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		if err := db.AutoMigrate(&model.WorkspaceGitSync{}); err != nil {
			t.Fatal(err)
		}
		for _, row := range []any{
			&model.WorkspaceGitSync{ID: 1, UserID: 30, WorkspaceID: 1, LastError: "boom"},
			&model.WorkspaceGitSync{ID: 2, UserID: 20, WorkspaceID: 2, LastError: "boom"},
			&model.WorkspaceGitSync{ID: 3, UserID: 40, WorkspaceID: 3},
			&model.TeamWorkspaceGitSync{ID: 1, TeamID: 1, UserID: 20, TeamWorkspaceID: 1, LastError: "boom"},
			&model.TeamWorkspaceGitSync{ID: 2, TeamID: 1, UserID: 10, TeamWorkspaceID: 2, LastError: "boom"},
			&model.TeamWorkspaceGitSync{ID: 3, TeamID: 1, UserID: 50, TeamWorkspaceID: 3},
		} {
			if err := db.Create(row).Error; err != nil {
				t.Fatal(err)
			}
		}
		if ids, err := r.ListFailedGitSyncAccounts(ctx); err != nil || fmt.Sprint(ids) != "[20 30]" {
			t.Errorf("failed accounts: %v (%v), want [20 30]", ids, err)
		}
		if ids, err := r.ListFailedTeamGitSyncAccounts(ctx); err != nil || fmt.Sprint(ids) != "[10 20]" {
			t.Errorf("failed team accounts: %v (%v), want [10 20]", ids, err)
		}
		// One account at a time, as a cluster instance asks when it is
		// routed there: by its own sync, a team workspace's, or none.
		for account, want := range map[int64][2]bool{30: {true, false}, 10: {false, true}, 20: {true, true}, 40: {}, 50: {}, 60: {}} {
			own, err := r.HasFailedGitSync(ctx, account)
			team, terr := r.HasFailedTeamGitSync(ctx, account)
			if err != nil || terr != nil || [2]bool{own, team} != want {
				t.Errorf("account %d failed: %v %v (%v, %v), want %v", account, own, team, err, terr, want)
			}
		}
	})
}

// Each statement failing fails the read or change, and a failed change
// leaves the team's version, the sync and the log as they were.
func TestTeamWorkspaceGitSyncFailsWithItsStatements(t *testing.T) {
	for _, c := range []struct{ kind, table string }{
		{"create", "addon_teams_workspace_git_syncs"}, {"create", "addon_teams_management_activities"},
	} {
		forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
			seedTeamSkills(t, db)
			failTeamStatement(t, db, c.kind, c.table, 0)
			if _, err := r.SaveTeamWorkspaceGitSync(context.Background(), teamSync(1, 1, tsBackend, tsAlice, "acme/skills"), 1, act()); !errors.Is(err, errTeamDB) {
				t.Errorf("%s %s failing a save answered %v", c.kind, c.table, err)
			}
			if teamVersion(db, 1) != 1 || countTeamRows(db, &model.TeamWorkspaceGitSync{}, "1 = 1") != 0 {
				t.Errorf("a failed save left version %d and a sync", teamVersion(db, 1))
			}
		})
	}
	for _, c := range []struct{ kind, table string }{
		{"delete", "addon_teams_workspace_git_syncs"}, {"create", "addon_teams_management_activities"},
	} {
		forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
			seedTeamSkills(t, db)
			db.Create(&model.TeamWorkspaceGitSync{ID: 1, TeamID: 1, TeamWorkspaceID: tsBackend, UserID: tsAlice})
			failTeamStatement(t, db, c.kind, c.table, 0)
			if _, err := r.DeleteTeamWorkspaceGitSync(context.Background(), tsAlice, 1, tsBackend, 1, act()); !errors.Is(err, errTeamDB) {
				t.Errorf("%s %s failing a stop answered %v", c.kind, c.table, err)
			}
			if teamVersion(db, 1) != 1 || countTeamRows(db, &model.TeamWorkspaceGitSync{}, "1 = 1") != 1 {
				t.Errorf("a failed stop left version %d, or took the sync", teamVersion(db, 1))
			}
		})
	}
	for _, c := range []struct {
		table string
		read  func(r Repository) error
	}{
		{"addon_teams_workspace_git_syncs", func(r Repository) error {
			_, err := r.GetTeamWorkspaceGitSync(context.Background(), tsAlice, 1, tsBackend)
			return err
		}},
		{"addon_teams_workspace_git_syncs", func(r Repository) error {
			_, err := r.ListFailedTeamGitSyncAccounts(context.Background())
			return err
		}},
		{"addon_teams_workspace_git_syncs", func(r Repository) error {
			_, err := r.HasFailedTeamGitSync(context.Background(), tsAlice)
			return err
		}},
		{"workspace_git_syncs", func(r Repository) error {
			_, err := r.ListFailedGitSyncAccounts(context.Background())
			return err
		}},
		{"workspace_git_syncs", func(r Repository) error {
			_, err := r.HasFailedGitSync(context.Background(), tsAlice)
			return err
		}},
	} {
		forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
			seedTeamSkills(t, db)
			if err := db.AutoMigrate(&model.WorkspaceGitSync{}); err != nil {
				t.Fatal(err)
			}
			failTeamStatement(t, db, "query", c.table, 0)
			if err := c.read(r); !errors.Is(err, errTeamDB) {
				t.Errorf("a %s query failing answered %v", c.table, err)
			}
		})
	}
}
