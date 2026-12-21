// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teams

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
)

var apiT0 = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

// seedTeam makes team 1, "core" at version 1, with user 10 in it, a
// workspace of theirs shared into the team workspace "Shared" with its
// tasks held back, and a Pano doc of theirs shared with the team.
func seedTeam(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, row := range []any{
		&teammodel.Team{ID: 1, Name: "core", Version: 1, CreatedAt: apiT0, UpdatedAt: apiT0},
		&teammodel.TeamMember{ID: 2, TeamID: 1, UserID: 10, CreatedAt: apiT0, UpdatedAt: apiT0},
		&teammodel.TeamWorkspace{ID: 3, TeamID: 1, Name: "Shared", NameKey: "shared", Version: 1, CreatedAt: apiT0, UpdatedAt: apiT0},
		&teammodel.WorkspaceShare{ID: 4, TeamID: 1, WorkspaceID: 100, UserID: 10, HideTasks: true, TeamWorkspaceID: 3, CreatedAt: apiT0, UpdatedAt: apiT0},
		&teammodel.PanoDocShare{ID: 5, TeamID: 1, DocID: 7, UserID: 10, CreatedAt: apiT0},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
}

// rowsOf is every row q selects, one line each, its columns in order.
func rowsOf(t *testing.T, q *gorm.DB) []string {
	t.Helper()
	rows, err := q.Rows()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	cols, _ := rows.Columns()
	var out []string
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		line := make([]string, len(cols))
		for i, c := range cols {
			line[i] = fmt.Sprintf("%s=%v", c, vals[i])
		}
		out = append(out, strings.Join(line, " "))
	}
	return out
}

// Another add-on reads a membership, holds a team's row and shares a Pano
// doc in its own transaction, and reads Teams' rows by the columns each
// query names.
func TestAPI(t *testing.T) {
	db := teamDB(t)
	seedTeam(t, db)

	if m, err := Member(db, 1, 10); err != nil || m.ID != 2 {
		t.Errorf("Member = %+v, %v", m, err)
	}
	if _, err := Member(db, 1, 11); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("Member of someone not in it: %v", err)
	}

	if err := db.Transaction(func(tx *gorm.DB) error { return LockTeam(tx, 1) }); err != nil {
		t.Errorf("LockTeam: %v", err)
	}
	var team teammodel.Team
	if err := db.First(&team, 1).Error; err != nil || team.Version != 1 || !team.UpdatedAt.Equal(apiT0) {
		t.Errorf("after LockTeam the team is %+v (%v): its version must not move", team, err)
	}
	if err := LockTeam(db, 2); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("LockTeam of no team: %v", err)
	}

	share := teammodel.PanoDocShare{ID: 20, TeamID: 1, DocID: 8, UserID: 10, CreatedAt: apiT0}
	act := teammodel.TeamManagementActivity{ID: 21, CreatedAt: apiT0}
	if made, err := SharePanoDoc(db, share, act); err != nil || !made {
		t.Fatalf("SharePanoDoc = %v, %v", made, err)
	}
	share.ID, act.ID = 22, 23
	if made, err := SharePanoDoc(db, share, act); err != nil || made {
		t.Errorf("SharePanoDoc of a doc shared already = %v, %v", made, err)
	}
	var acts []teammodel.TeamManagementActivity
	db.Order("id").Find(&acts)
	if len(acts) != 1 || acts[0].ID != 21 || acts[0].TeamID != 1 || acts[0].ActorUserID != 10 ||
		acts[0].Action != teammodel.TeamActivityPanoShared || acts[0].Details != "{}" {
		t.Errorf("the team's activity is %+v, want the one share", acts)
	}

	for name, c := range map[string]struct {
		q    *gorm.DB
		want []string
	}{
		"Members": {Members(db), []string{"team_id=1 user_id=10"}},
		"Teams":   {Teams(db), []string{"id=1 name=core"}},
		"WorkspaceShares": {WorkspaceShares(db),
			[]string{"team_id=1 workspace_id=100 user_id=10 hide_tasks=1 team_workspace_id=3"}},
		"TeamWorkspaces": {TeamWorkspaces(db), []string{"id=3 team_id=1 name=Shared name_key=shared"}},
		"PanoDocShares":  {PanoDocShares(db).Order("doc_id"), []string{"team_id=1 doc_id=7 user_id=10", "team_id=1 doc_id=8 user_id=10"}},
	} {
		if got := rowsOf(t, c.q); !slices.Equal(got, c.want) {
			t.Errorf("%s selects %q, want %q", name, got, c.want)
		}
	}
	// Joined as a derived table, and filtered as a subquery.
	var ids []int64
	if err := db.Table("(?) AS m", Members(db)).Where("m.team_id IN (?)", Members(db).Select("team_id").Where("user_id = ?", 10)).
		Pluck("m.user_id", &ids).Error; err != nil || !slices.Equal(ids, []int64{10}) {
		t.Errorf("the members of user 10's teams are %v (%v)", ids, err)
	}

	// A statement that fails is LockTeam's error.
	broken := teamDB(t)
	if s, err := broken.DB(); err == nil {
		_ = s.Close()
	}
	if err := LockTeam(broken, 1); err == nil || errors.Is(err, addon.ErrNotFound) {
		t.Errorf("LockTeam on a closed database: %v", err)
	}
}

// Teams' changes run the hooks other add-ons added, in the order they added
// them, each on the change's transaction, until one fails; a nil one is
// skipped.
func TestAddHooks(t *testing.T) {
	added.mu.Lock()
	saved := added.all
	added.all = nil
	added.mu.Unlock()
	t.Cleanup(func() {
		added.mu.Lock()
		added.all = saved
		added.mu.Unlock()
	})

	var calls []string
	errRefused := errors.New("refused")
	recording := func(name string, fail bool) Hooks {
		call := func(tx *gorm.DB, hook string, args ...any) error {
			if tx == nil {
				t.Errorf("%s %s ran on no transaction", name, hook)
			}
			calls = append(calls, fmt.Sprint(name, " ", hook, args))
			if fail {
				return errRefused
			}
			return nil
		}
		return Hooks{
			TeamDeleting: func(tx *gorm.DB, teamID int64) error { return call(tx, "TeamDeleting", teamID) },
			MemberLeaving: func(tx *gorm.DB, teamID, callerID, userID int64, at time.Time) error {
				return call(tx, "MemberLeaving", teamID, callerID, userID, at.Equal(apiT0))
			},
			WorkspaceUnshared: func(tx *gorm.DB, teamID, workspaceID, userID int64, at time.Time) error {
				return call(tx, "WorkspaceUnshared", teamID, workspaceID, userID, at.Equal(apiT0))
			},
			PanoDocUnshared: func(tx *gorm.DB, teamID, docID int64) error { return call(tx, "PanoDocUnshared", teamID, docID) },
		}
	}
	AddHooks(recording("a", false))
	AddHooks(Hooks{})
	AddHooks(recording("b", true))
	AddHooks(recording("c", false))

	locked := int64(0)
	deps := hookDeps(func(_ *gorm.DB, userID int64) error { locked = userID; return nil }, addon.Hooks{})
	tx := &gorm.DB{}
	for _, err := range []error{
		deps.LockUser(tx, 42),
		deps.TeamDeleting(tx, 1),
		deps.MemberLeaving(tx, 1, 10, 11, apiT0),
		deps.WorkspaceUnshared(tx, 1, 100, 10, apiT0),
		deps.PanoDocUnshared(tx, 1, 7),
	}[1:] {
		if !errors.Is(err, errRefused) {
			t.Errorf("a hook that refuses: %v", err)
		}
	}
	want := []string{
		"a TeamDeleting[1]", "b TeamDeleting[1]",
		"a MemberLeaving[1 10 11 true]", "b MemberLeaving[1 10 11 true]",
		"a WorkspaceUnshared[1 100 10 true]", "b WorkspaceUnshared[1 100 10 true]",
		"a PanoDocUnshared[1 7]", "b PanoDocUnshared[1 7]",
	}
	if !slices.Equal(calls, want) || locked != 42 {
		t.Errorf("calls %q, locked %d; want %q, 42", calls, locked, want)
	}

	// With none failing, every one runs.
	added.mu.Lock()
	added.all = added.all[:2]
	added.mu.Unlock()
	calls = nil
	if err := hookDeps(nil, addon.Hooks{}).PanoDocUnshared(tx, 2, 8); err != nil || !slices.Equal(calls, []string{"a PanoDocUnshared[2 8]"}) {
		t.Errorf("PanoDocUnshared = %v, calls %q", err, calls)
	}
}

// Until they are removed, the server's four team hooks (Host.Hooks, every
// registered add-on's addon.Hooks) run for each of Teams' changes too, after
// the hooks added to Teams' own list and on the same transaction; an error
// from either list stops the change there.
func TestHookDepsRunTheServersTeamHooks(t *testing.T) {
	added.mu.Lock()
	saved := added.all
	added.all = nil
	added.mu.Unlock()
	t.Cleanup(func() {
		added.mu.Lock()
		added.all = saved
		added.mu.Unlock()
	})

	var calls []string
	errRefused := errors.New("refused")
	fail := ""
	call := func(tx *gorm.DB, name string, args ...any) error {
		if tx == nil {
			t.Errorf("%s ran on no transaction", name)
		}
		calls = append(calls, fmt.Sprint(name, args))
		if name == fail {
			return errRefused
		}
		return nil
	}
	AddHooks(Hooks{
		TeamDeleting: func(tx *gorm.DB, teamID int64) error { return call(tx, "added TeamDeleting", teamID) },
		MemberLeaving: func(tx *gorm.DB, teamID, callerID, userID int64, at time.Time) error {
			return call(tx, "added MemberLeaving", teamID, callerID, userID)
		},
		WorkspaceUnshared: func(tx *gorm.DB, teamID, workspaceID, userID int64, at time.Time) error {
			return call(tx, "added WorkspaceUnshared", teamID, workspaceID, userID)
		},
		PanoDocUnshared: func(tx *gorm.DB, teamID, docID int64) error { return call(tx, "added PanoDocUnshared", teamID, docID) },
	})
	deps := hookDeps(nil, addon.Hooks{
		TeamDeleting: func(tx *gorm.DB, teamID int64) error { return call(tx, "server TeamDeleting", teamID) },
		MemberLeaving: func(tx *gorm.DB, teamID, callerID, userID int64, at time.Time) error {
			return call(tx, "server MemberLeaving", teamID, callerID, userID, at.Equal(apiT0))
		},
		WorkspaceUnshared: func(tx *gorm.DB, teamID, workspaceID, userID int64, at time.Time) error {
			return call(tx, "server WorkspaceUnshared", teamID, workspaceID, userID, at.Equal(apiT0))
		},
		PanoDocUnshared: func(tx *gorm.DB, teamID, docID int64) error { return call(tx, "server PanoDocUnshared", teamID, docID) },
	})
	tx := &gorm.DB{}
	changes := []func() error{
		func() error { return deps.TeamDeleting(tx, 1) },
		func() error { return deps.MemberLeaving(tx, 1, 10, 11, apiT0) },
		func() error { return deps.WorkspaceUnshared(tx, 1, 100, 10, apiT0) },
		func() error { return deps.PanoDocUnshared(tx, 1, 7) },
	}
	for _, change := range changes {
		if err := change(); err != nil {
			t.Errorf("a change whose hooks all pass: %v", err)
		}
	}
	want := []string{
		"added TeamDeleting[1]", "server TeamDeleting[1]",
		"added MemberLeaving[1 10 11]", "server MemberLeaving[1 10 11 true]",
		"added WorkspaceUnshared[1 100 10]", "server WorkspaceUnshared[1 100 10 true]",
		"added PanoDocUnshared[1 7]", "server PanoDocUnshared[1 7]",
	}
	if !slices.Equal(calls, want) {
		t.Errorf("calls %q, want %q", calls, want)
	}

	// A refusal from Teams' own list runs no server hook; one from the
	// server's is the change's error.
	for _, c := range []struct {
		fail string
		want []string
	}{
		{"added TeamDeleting", []string{"added TeamDeleting[1]"}},
		{"server TeamDeleting", []string{"added TeamDeleting[1]", "server TeamDeleting[1]"}},
	} {
		fail, calls = c.fail, nil
		if err := changes[0](); !errors.Is(err, errRefused) || !slices.Equal(calls, c.want) {
			t.Errorf("%s refusing: %v, calls %q, want %q", c.fail, err, calls, c.want)
		}
	}
}
