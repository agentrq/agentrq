// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamrepo

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
	"gorm.io/gorm"
)

// joiner seeds user 11, who joins teams, in teams 2 to 1+n.
func joiner(t *testing.T, db *gorm.DB, n int) {
	t.Helper()
	if err := db.Create(&userRow{ID: 11, Name: "Eleven", Email: "a@x.io"}).Error; err != nil {
		t.Fatal(err)
	}
	for i := range n {
		id := int64(2 + i)
		if err := db.Create(&teammodel.Team{ID: id, Name: "t", Version: 1, CreatedAt: teamT0}).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&teammodel.TeamMember{ID: 100 + id, TeamID: id, UserID: 11}).Error; err != nil {
			t.Fatal(err)
		}
	}
}

// newTeam is team id, created by user 11.
func newTeam(id int64) (teammodel.Team, teammodel.TeamMember) {
	return teammodel.Team{ID: id, Name: "new", CreatedAt: teamT0}, teammodel.TeamMember{ID: 200 + id, TeamID: id, UserID: 11, CreatedAt: teamT0}
}

func TestCreateTeamStopsAtTheAccountsTeamCap(t *testing.T) {
	forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r *Repo) {
		ctx := context.Background()
		joiner(t, db, 1)
		team, first := newTeam(10)
		if err := r.CreateTeam(ctx, team, first, 2, act()); err != nil {
			t.Fatalf("a 2nd team with a cap of 2 returned %v", err)
		}
		team, first = newTeam(11)
		if err := r.CreateTeam(ctx, team, first, 2, act()); !errors.Is(err, ErrTeamCapReached) {
			t.Errorf("a 3rd team with a cap of 2 returned %v, want ErrTeamCapReached", err)
		}
		if n := countTeamRows(db, &teammodel.Team{}, "id = 11"); n != 0 {
			t.Errorf("a refused team left %d rows, want 0", n)
		}
		if n := countTeamRows(db, &teammodel.TeamManagementActivity{}, "team_id = 11"); n != 0 {
			t.Errorf("a refused team left %d activities, want 0", n)
		}
		if err := r.CreateTeam(ctx, team, first, 0, act()); err != nil {
			t.Errorf("a team with no cap returned %v", err)
		}
	})
}

// Lowering the cap below what an account is in takes no team away: it only
// stops another one.
func TestAnAccountPastALoweredCapKeepsItsTeams(t *testing.T) {
	forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r *Repo) {
		ctx := context.Background()
		joiner(t, db, 2)
		team, first := newTeam(10)
		if err := r.CreateTeam(ctx, team, first, 1, act()); !errors.Is(err, ErrTeamCapReached) {
			t.Errorf("a team past a cap of 1 returned %v, want ErrTeamCapReached", err)
		}
		if n := countTeamRows(db, &teammodel.TeamMember{}, "user_id = 11"); n != 2 {
			t.Errorf("the account is in %d teams, want the 2 it had", n)
		}
		if teams, err := r.ListTeamsForUser(ctx, 11); err != nil || len(teams) != 2 {
			t.Errorf("listed %d teams (%v), want 2", len(teams), err)
		}
	})
}

func TestAcceptStopsAtTheAccountsTeamCap(t *testing.T) {
	forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r *Repo) {
		ctx := context.Background()
		joiner(t, db, 2)
		if _, err := r.CreateTeamInvitation(ctx, invitation(1, "a@x.io", teamT0), 1, teamT0.Add(-24*time.Hour), 10, 0, act()); err != nil {
			t.Fatal(err)
		}
		m := teammodel.TeamMember{ID: 30, TeamID: 1, UserID: 11, CreatedAt: teamT0}
		before := teamVersion(db, 1)
		if err := r.AcceptTeamInvitation(ctx, 1, m, teamT0, 2, act()); !errors.Is(err, ErrTeamCapReached) {
			t.Fatalf("joining a 3rd team with a cap of 2 returned %v, want ErrTeamCapReached", err)
		}
		if n := countTeamRows(db, &teammodel.TeamMember{}, "team_id = 1 AND user_id = 11"); n != 0 {
			t.Errorf("a refused accept added %d members, want 0", n)
		}
		if n := countTeamRows(db, &teammodel.TeamInvitation{}, "id = 1 AND "+PendingInvitation); n != 1 {
			t.Error("a refused accept used the invitation up")
		}
		if v := teamVersion(db, 1); v != before {
			t.Errorf("a refused accept moved the team to version %d, want %d", v, before)
		}
		if err := r.AcceptTeamInvitation(ctx, 1, m, teamT0, 3, act()); err != nil {
			t.Fatalf("joining a 3rd team with a cap of 3 returned %v", err)
		}
		if n := countTeamRows(db, &teammodel.TeamMember{}, "team_id = 1 AND user_id = 11"); n != 1 {
			t.Errorf("the accept added %d members, want 1", n)
		}
	})
}

// An invitation to a team the account is already in, accepted at the cap,
// adds no team: it is not refused.
func TestAcceptIntoATeamAlreadyInIsNotCapped(t *testing.T) {
	forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r *Repo) {
		ctx := context.Background()
		joiner(t, db, 0)
		if _, err := r.CreateTeamInvitation(ctx, invitation(1, "a@x.io", teamT0), 1, teamT0.Add(-24*time.Hour), 10, 0, act()); err != nil {
			t.Fatal(err)
		}
		db.Create(&teammodel.TeamMember{ID: 30, TeamID: 1, UserID: 11})
		if err := r.AcceptTeamInvitation(ctx, 1, teammodel.TeamMember{ID: 31, TeamID: 1, UserID: 11}, teamT0, 1, act()); err != nil {
			t.Errorf("accepting into a team already in, at the cap, returned %v", err)
		}
	})
}

// A team the account joined, committed while this one waited for its lock,
// counts: the count runs under the account's lock.
func TestTeamCapReadsUnderTheAccountsLock(t *testing.T) {
	forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r *Repo) {
		joiner(t, db, 0)
		tx := db.Begin()
		if err := tx.Exec("UPDATE users SET id = id WHERE id = ?", 11).Error; err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() {
			team, first := newTeam(10)
			done <- r.CreateTeam(context.Background(), team, first, 1, act())
		}()
		time.Sleep(200 * time.Millisecond) // waiting for the lock by now
		if err := tx.Create(&teammodel.TeamMember{ID: 30, TeamID: 1, UserID: 11}).Error; err != nil {
			tx.Rollback()
			t.Fatal(err)
		}
		if err := tx.Commit().Error; err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			if !errors.Is(err, ErrTeamCapReached) {
				t.Errorf("a team past the cap once the other committed returned %v, want ErrTeamCapReached", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("the create never finished")
		}
	})
}

func TestTeamCapFailures(t *testing.T) {
	ctx := context.Background()
	invite := func(t *testing.T, r *Repo) {
		t.Helper()
		if _, err := r.CreateTeamInvitation(ctx, invitation(1, "a@x.io", teamT0), 1, teamT0.Add(-24*time.Hour), 10, 0, act()); err != nil {
			t.Fatal(err)
		}
	}
	accept := func(r *Repo) error {
		return r.AcceptTeamInvitation(ctx, 1, teammodel.TeamMember{ID: 30, TeamID: 1, UserID: 11}, teamT0, 2, act())
	}
	t.Run("an unknown account", func(t *testing.T) {
		forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r *Repo) {
			team, first := newTeam(10)
			if err := r.CreateTeam(ctx, team, first, 2, act()); !errors.Is(err, addon.ErrNotFound) {
				t.Errorf("an account that is gone returned %v, want addon.ErrNotFound", err)
			}
		})
	})
	t.Run("counting the account's teams", func(t *testing.T) {
		forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r *Repo) {
			joiner(t, db, 0)
			failTeamStatement(t, db, "query", "addon_teams_members", 0)
			team, first := newTeam(10)
			if err := r.CreateTeam(ctx, team, first, 2, act()); !errors.Is(err, errTeamDB) {
				t.Errorf("a failed count returned %v, want %v", err, errTeamDB)
			}
		})
	})
	t.Run("reading whether the invitee is in the team", func(t *testing.T) {
		forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r *Repo) {
			joiner(t, db, 0)
			invite(t, r)
			failTeamStatement(t, db, "query", "addon_teams_members", 1)
			if err := accept(r); !errors.Is(err, errTeamDB) {
				t.Errorf("a failed membership read returned %v, want %v", err, errTeamDB)
			}
		})
	})
	t.Run("counting the invitee's teams", func(t *testing.T) {
		forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r *Repo) {
			joiner(t, db, 0)
			invite(t, r)
			failTeamStatement(t, db, "query", "addon_teams_members", 2)
			if err := accept(r); !errors.Is(err, errTeamDB) {
				t.Errorf("a failed count returned %v, want %v", err, errTeamDB)
			}
		})
	})
}
