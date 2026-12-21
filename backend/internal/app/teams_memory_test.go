// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
	"github.com/agentrq/agentrq/backend/addons/teams/teamparts"
	"github.com/agentrq/agentrq/backend/internal/controller/agentworkspace"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// The agent memory of a workspace shared with teams: the server's memory
// tool over the Teams add-on's parts, on one database.

// What the agent of a team workspace reads, as the Teams add-on's parts
// word it.
const (
	tmTeammateMemoryReadOnly = "a teammate's memory is read-only: save to your own memory instead"
	tmNotTeammate            = "no team this workspace is shared with has that workspace: load memory.md for the ones it has"
)

// memFork is the fork of Bob's (memUser's) workspace memParent.
const memFork = int64(20)

// tmMemIDs numbers the memories the agents save.
type tmMemIDs struct{ n int64 }

func (s *tmMemIDs) NextID() int64        { s.n++; return 5000 + s.n }
func (s *tmMemIDs) NextIDString() string { return monoflake.ID(s.NextID()).String() }

// In a workspace shared with teams, memory.md is the index of its team
// workspaces: every workspace in the team workspace of each of its shares,
// once, by owner, the agent's own marked. A member's memory reads by
// its workspace's id, only while a team lets the owner read it, and never
// writes; the agent's own memory still reads and writes, plainly or by its
// own id. A workspace in no team keeps its own memory.md.
func TestTeamsATeamWorkspacesMemoryIsAnIndexOfItsMembers(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.User{}, &model.Workspace{}, &model.Memory{}, &teammodel.Team{},
		&teammodel.TeamMember{}, &teammodel.WorkspaceShare{}, &teammodel.MemoryExclusion{}); err != nil {
		t.Fatal(err)
	}
	const (
		alice, carol, dave, erin     = int64(1001), int64(1003), int64(1004), int64(1005)
		aliceAPI, carolWeb, carolOld = int64(31), int64(32), int64(33)
		daveAPI, erinAPI             = int64(34), int64(35)
		team1, team2                 = int64(71), int64(72)
	)
	archived := time.Now()
	rows := []any{
		&model.User{ID: memUser, Name: "Bob", Email: "bob@x"}, &model.User{ID: alice, Name: "alice", Email: "alice@x"},
		&model.User{ID: carol, Name: "Carol", Email: "carol@x"}, &model.User{ID: dave, Name: "Dave", Email: "dave@x"},
		&model.User{ID: erin, Name: "", Email: "erin@x"},
		&model.Workspace{ID: memParent, UserID: memUser, Name: "api"},
		&model.Workspace{ID: memFork, UserID: memUser, Name: "api fork", ForkOfID: memParent},
		&model.Workspace{ID: aliceAPI, UserID: alice, Name: "API"},
		&model.Workspace{ID: carolWeb, UserID: carol, Name: "web"},
		&model.Workspace{ID: carolOld, UserID: carol, Name: "api", ArchivedAt: &archived},
		&model.Workspace{ID: daveAPI, UserID: dave, Name: "api"},
		&model.Workspace{ID: erinAPI, UserID: erin, Name: " Api "},
		&teammodel.Team{ID: team1, Name: "one", Version: 1}, &teammodel.Team{ID: team2, Name: "two", Version: 1},
	}
	for i, m := range [][2]int64{{team1, memUser}, {team1, alice}, {team1, carol}, {team2, memUser}, {team2, erin}} {
		rows = append(rows, &teammodel.TeamMember{ID: int64(100 + i), TeamID: m[0], UserID: m[1]})
	}
	// Team workspaces: 1 is team one's api, 2 its web, 3 team two's api.
	for i, s := range [][4]int64{{team1, memParent, memUser, 1}, {team1, aliceAPI, alice, 1}, {team1, carolWeb, carol, 2},
		{team1, carolOld, carol, 1}, {team2, memParent, memUser, 3}, {team2, erinAPI, erin, 3}} {
		rows = append(rows, &teammodel.WorkspaceShare{ID: int64(200 + i), TeamID: s[0], WorkspaceID: s[1], UserID: s[2], TeamWorkspaceID: s[3]})
	}
	for i, m := range [][3]any{{memUser, memParent, "mine"}, {alice, aliceAPI, "alice's"}, {carol, carolWeb, "web's"}, {dave, daveAPI, "dave's"}} {
		rows = append(rows, &model.Memory{ID: int64(300 + i), UserID: m[0].(int64), WorkspaceID: m[1].(int64), Name: "memory.md", Content: m[2].(string)})
	}
	for _, r := range rows {
		if err := db.Create(r).Error; err != nil {
			t.Fatal(err)
		}
	}
	repo := base.New(tmConn{db})
	store := teamStore(tmConn{db})
	ctx := context.Background()
	memoryOf := func(ws int64) agentworkspace.Memory {
		w, err := repo.SystemGetWorkspace(ctx, ws)
		if err != nil {
			t.Fatal(err)
		}
		deps := agentworkspace.Deps{Repo: repo, IDs: &tmMemIDs{}, SharedMemory: teamparts.Parts(store).WorkspaceMemory}
		return agentworkspace.New(deps, ws, w.ContentID(), monoflake.ID(w.UserID).String(), w).Memory()
	}
	id := func(ws int64) string { return monoflake.ID(ws).String() }
	bob, fork := memoryOf(memParent), memoryOf(memFork)

	want := teamparts.IndexHeader + "\n" +
		"A member: " + id(erinAPI) + "/memory.md\n" +
		"alice: " + id(aliceAPI) + "/memory.md\n" +
		"Bob: " + id(memParent) + "/memory.md (your actual memory that you can update)\n"
	for _, m := range []agentworkspace.Memory{bob, fork} {
		if got, version, found, err := m.Load(ctx, "memory.md"); err != nil || !found || got != want || version != entity.BuiltMemoryVersion {
			t.Fatalf("the index: %v %v %d\n%s\nwant\n%s", found, err, version, got, want)
		}
	}

	// The index is never saved: a plain save names the agent's own memory
	// to save instead, which saves at the version its load shows.
	if _, err := fork.Save(ctx, "memory.md", "x", 0); err == nil || !strings.Contains(err.Error(), id(memParent)+"/memory.md") {
		t.Errorf("a plain save of the index: %v", err)
	}
	_, version, _, _ := bob.Load(ctx, id(memParent)+"/memory.md")
	if v, err := bob.Save(ctx, id(memParent)+"/memory.md", "mine", version); err != nil || v != version+1 {
		t.Errorf("the agent's own memory.md by its id: %d %v", v, err)
	}
	if got, _, found, err := bob.Load(ctx, id(aliceAPI)+"/memory.md"); err != nil || !found || got != "alice's" {
		t.Errorf("a member's memory: %q %v %v", got, found, err)
	}
	if _, _, found, err := bob.Load(ctx, id(erinAPI)+"/memory.md"); err != nil || found {
		t.Errorf("a member's memory never written: %v %v", found, err)
	}
	if got, _, found, err := bob.Load(ctx, id(memParent)+"/memory.md"); err != nil || !found || got != "mine" {
		t.Errorf("the agent's own memory by its id: %q %v %v", got, found, err)
	}
	for _, other := range []int64{carolWeb, carolOld, daveAPI, 999} {
		if _, _, _, err := bob.Load(ctx, id(other)+"/memory.md"); err == nil || err.Error() != tmNotTeammate {
			t.Errorf("workspace %d is no member's of the team workspace: %v", other, err)
		}
	}
	if _, err := bob.Save(ctx, id(aliceAPI)+"/memory.md", "x", 0); err == nil || err.Error() != tmTeammateMemoryReadOnly {
		t.Errorf("save to a member's: %v", err)
	}
	if _, err := bob.Delete(ctx, id(aliceAPI)+"/memory.md"); err == nil || err.Error() != tmTeammateMemoryReadOnly {
		t.Errorf("delete a member's: %v", err)
	}
	if _, err := fork.Save(ctx, id(memParent)+"/notes.md", "n", 0); err != nil {
		t.Fatal(err)
	}
	if got, _, _, _ := bob.Load(ctx, "notes.md"); got != "n" {
		t.Errorf("saved by its own id, read plainly: %q", got)
	}
	if deleted, err := bob.Delete(ctx, id(memParent)+"/notes.md"); err != nil || !deleted {
		t.Errorf("delete by its own id: %v %v", deleted, err)
	}

	// Bob leaves Alice out: she is gone from his index, her memory no longer
	// reads through it, and his own line stays. Alice's own index, and
	// Erin's choice about Alice, are not Bob's: they change nothing for him.
	for _, e := range []teammodel.MemoryExclusion{
		{WorkspaceID: memParent, UserID: memUser, ExcludedUserID: alice},
		{WorkspaceID: memParent, UserID: memUser, ExcludedUserID: memUser},
		{WorkspaceID: erinAPI, UserID: erin, ExcludedUserID: erin},
	} {
		if err := store.ExcludeTeammateMemory(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	without := teamparts.IndexHeader + "\n" +
		"A member: " + id(erinAPI) + "/memory.md\n" +
		"Bob: " + id(memParent) + "/memory.md (your actual memory that you can update)\n"
	if got, _, _, err := bob.Load(ctx, "memory.md"); err != nil || got != without {
		t.Errorf("the index without alice: %v\n%s\nwant\n%s", err, got, without)
	}
	if _, _, _, err := bob.Load(ctx, id(aliceAPI)+"/memory.md"); err == nil || err.Error() != tmNotTeammate {
		t.Errorf("an excluded teammate's memory: %v", err)
	}
	if got, _, _, err := memoryOf(aliceAPI).Load(ctx, "memory.md"); err != nil || !strings.Contains(got, "Bob: "+id(memParent)) {
		t.Errorf("alice's own index still lists bob: %v\n%s", err, got)
	}
	if err := store.IncludeTeammateMemory(ctx, memUser, memParent, alice); err != nil {
		t.Fatal(err)
	}
	if got, _, _, err := bob.Load(ctx, "memory.md"); err != nil || got != want {
		t.Errorf("the index with alice back: %v\n%s", err, got)
	}

	// Out of team two, Bob no longer reads Erin's memory, though her share
	// is still listed there.
	if err := db.Where("team_id = ? AND user_id = ?", team2, memUser).Delete(&teammodel.TeamMember{}).Error; err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := bob.Load(ctx, id(erinAPI)+"/memory.md"); err == nil || err.Error() != tmNotTeammate {
		t.Errorf("a team that no longer lets the owner read it: %v", err)
	}

	// Shared nowhere, memory.md is the workspace's own.
	daves := memoryOf(daveAPI)
	got, version, found, err := daves.Load(ctx, "memory.md")
	if err != nil || !found || got != "dave's" {
		t.Errorf("a workspace in no team: %q %v %v", got, found, err)
	}
	if v, err := daves.Save(ctx, "memory.md", "dave's too", version); err != nil || v != version+1 {
		t.Errorf("a plain save in no team: %d %v", v, err)
	}
}
