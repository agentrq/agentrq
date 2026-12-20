// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentworkspace

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teamparts"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	mock_repository "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
)

type sqliteConn struct{ db *gorm.DB }

func (c sqliteConn) Conn(context.Context) *gorm.DB { return c.db }
func (c sqliteConn) Close(context.Context)         {}

type countingIDs struct{ n atomic.Int64 }

func (c *countingIDs) NextID() int64        { return 5000 + c.n.Add(1) }
func (c *countingIDs) NextIDString() string { return monoflake.ID(c.NextID()).String() }

const (
	memUser   = int64(482467435371298817)
	memParent = int64(10)
	memFork   = int64(20)
)

var errRepo = errors.New("database unavailable")

// What the agent of a team workspace reads, as the Teams add-on's parts word it.
const (
	errTeammateMemoryReadOnly err = "a teammate's memory is read-only: save to your own memory instead"
	errNotTeammate            err = "no team this workspace is shared with has that workspace: load memory.md for the ones it has"
	teamIndexHeader               = "This is a shared team memory for this workspace, each user's agent built its own memory:"
)

// memoryOf is ws's memory as the app builds it: under the workspace's owner,
// and its parent's for a fork.
func memoryOf(t *testing.T, repo base.Repository, ids *countingIDs, ws int64) Memory {
	t.Helper()
	w, err := repo.SystemGetWorkspace(context.Background(), ws)
	if err != nil {
		t.Fatal(err)
	}
	return New(Deps{Repo: repo, IDs: ids, SharedMemory: teamparts.Parts(repo).WorkspaceMemory}, ws, w.ContentID(), monoflake.ID(w.UserID).String(), w).Memory()
}

// A fork's agent reads its parent's memory.md, and what it saves is the
// parent's: a fork writes its learnings into the parent's memory.
func TestAForksMemoryIsItsParents(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Workspace{}, &model.Memory{}); err != nil {
		t.Fatal(err)
	}
	for _, w := range []model.Workspace{
		{ID: memParent, UserID: memUser, Name: "api"},
		{ID: memFork, UserID: memUser, Name: "api fork", ForkOfID: memParent},
	} {
		if err := db.Create(&w).Error; err != nil {
			t.Fatal(err)
		}
	}
	repo := base.New(sqliteConn{db: db})
	ids := &countingIDs{}
	ctx := context.Background()
	memoryOf := func(ws int64) Memory { return memoryOf(t, repo, ids, ws) }
	parent, fork := memoryOf(memParent), memoryOf(memFork)

	if version, err := parent.Save(ctx, "MEMORY.md", "# Index", 0); err != nil || version != 1 {
		t.Fatalf("creating memory.md returned version %d, %v; want version 1", version, err)
	}
	got, version, found, err := fork.Load(ctx, "MEMORY.md")
	if err != nil || !found || got != "# Index" || version != 1 {
		t.Fatalf("the fork's loadMemory: %q at version %d, %v, %v; want the parent's at version 1", got, version, found, err)
	}
	// The fork's agent saving on the version it read moves the parent's
	// memory on, so the parent's agent saving on that version is refused.
	if version, err := fork.Save(ctx, "MEMORY.md", "# Index\n- fork", 1); err != nil || version != 2 {
		t.Fatalf("the fork saving version 1 returned version %d, %v; want version 2", version, err)
	}
	if _, err := parent.Save(ctx, "MEMORY.md", "# Index\n- parent", 1); err != base.ErrVersionConflict {
		t.Fatalf("the parent saving version 1 after the fork returned %v, want a version conflict", err)
	}

	if _, err := fork.Save(ctx, "deploys.md", "how we ship", 0); err != nil {
		t.Fatal(err)
	}
	if got, _, found, _ := parent.Load(ctx, "deploys.md"); !found || got != "how we ship" {
		t.Fatalf("the parent reads what the fork saved: %q, %v", got, found)
	}

	if deleted, err := fork.Delete(ctx, "deploys.md"); err != nil || !deleted {
		t.Fatalf("the fork's deleteMemory: %v, %v", deleted, err)
	}
	if _, _, found, _ := parent.Load(ctx, "deploys.md"); found {
		t.Fatal("deleted from the fork, the parent still has it")
	}
	if deleted, err := fork.Delete(ctx, "deploys.md"); err != nil || deleted {
		t.Fatalf("deleting it again: %v, %v; want nothing to delete", deleted, err)
	}
	if _, _, found, err := fork.Load(ctx, "never.md"); err != nil || found {
		t.Fatalf("a memory never written: %v, %v", found, err)
	}
}

func TestWorkspaceMemoryReportsStorageFailures(t *testing.T) {
	ctrl := gomock.NewController(t)
	repo := mock_repository.NewMockRepository(ctrl)
	m := New(Deps{Repo: repo, IDs: &countingIDs{}, SharedMemory: teamparts.Parts(repo).WorkspaceMemory}, memParent, memParent, monoflake.ID(memUser).String(), model.Workspace{}).Memory()
	ctx := context.Background()

	repo.EXPECT().GetMemory(gomock.Any(), memUser, memParent, "MEMORY.md").Return(model.Memory{}, errRepo)
	if _, _, _, err := m.Load(ctx, "MEMORY.md"); err != errRepo {
		t.Errorf("load: %v", err)
	}
	repo.EXPECT().DeleteMemory(gomock.Any(), memUser, memParent, "MEMORY.md").Return(errRepo)
	if _, err := m.Delete(ctx, "MEMORY.md"); err != errRepo {
		t.Errorf("delete: %v", err)
	}
}

// In a workspace shared with teams, memory.md is the index of its team
// workspaces: every workspace in the team workspace of each of its shares,
// once, by owner, the agent's own marked. A member's memory reads by
// its workspace's id, only while a team lets the owner read it, and never
// writes; the agent's own memory still reads and writes, plainly or by its
// own id. A workspace in no team keeps its own memory.md.
func TestATeamWorkspacesMemoryIsAnIndexOfItsMembers(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.User{}, &model.Workspace{}, &model.Memory{}, &model.Team{},
		&model.TeamMember{}, &model.WorkspaceShare{}, &model.MemoryExclusion{}); err != nil {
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
		&model.Team{ID: team1, Name: "one", Version: 1}, &model.Team{ID: team2, Name: "two", Version: 1},
	}
	for i, m := range [][2]int64{{team1, memUser}, {team1, alice}, {team1, carol}, {team2, memUser}, {team2, erin}} {
		rows = append(rows, &model.TeamMember{ID: int64(100 + i), TeamID: m[0], UserID: m[1]})
	}
	// Team workspaces: 1 is team one's api, 2 its web, 3 team two's api.
	for i, s := range [][4]int64{{team1, memParent, memUser, 1}, {team1, aliceAPI, alice, 1}, {team1, carolWeb, carol, 2},
		{team1, carolOld, carol, 1}, {team2, memParent, memUser, 3}, {team2, erinAPI, erin, 3}} {
		rows = append(rows, &model.WorkspaceShare{ID: int64(200 + i), TeamID: s[0], WorkspaceID: s[1], UserID: s[2], TeamWorkspaceID: s[3]})
	}
	for i, m := range [][3]any{{memUser, memParent, "mine"}, {alice, aliceAPI, "alice's"}, {carol, carolWeb, "web's"}, {dave, daveAPI, "dave's"}} {
		rows = append(rows, &model.Memory{ID: int64(300 + i), UserID: m[0].(int64), WorkspaceID: m[1].(int64), Name: "memory.md", Content: m[2].(string)})
	}
	for _, r := range rows {
		if err := db.Create(r).Error; err != nil {
			t.Fatal(err)
		}
	}
	repo := base.New(sqliteConn{db: db})
	ctx := context.Background()
	memoryOf := func(ws int64) Memory { return memoryOf(t, repo, &countingIDs{}, ws) }
	id := func(ws int64) string { return monoflake.ID(ws).String() }
	bob, fork := memoryOf(memParent), memoryOf(memFork)

	want := teamIndexHeader + "\n" +
		"A member: " + id(erinAPI) + "/memory.md\n" +
		"alice: " + id(aliceAPI) + "/memory.md\n" +
		"Bob: " + id(memParent) + "/memory.md (your actual memory that you can update)\n"
	for _, m := range []Memory{bob, fork} {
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
		if _, _, _, err := bob.Load(ctx, id(other)+"/memory.md"); err != errNotTeammate {
			t.Errorf("workspace %d is no member's of the team workspace: %v", other, err)
		}
	}
	if _, err := bob.Save(ctx, id(aliceAPI)+"/memory.md", "x", 0); err != errTeammateMemoryReadOnly {
		t.Errorf("save to a member's: %v", err)
	}
	if _, err := bob.Delete(ctx, id(aliceAPI)+"/memory.md"); err != errTeammateMemoryReadOnly {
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
	for _, e := range []model.MemoryExclusion{
		{WorkspaceID: memParent, UserID: memUser, ExcludedUserID: alice},
		{WorkspaceID: memParent, UserID: memUser, ExcludedUserID: memUser},
		{WorkspaceID: erinAPI, UserID: erin, ExcludedUserID: erin},
	} {
		if err := repo.ExcludeTeammateMemory(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	without := teamIndexHeader + "\n" +
		"A member: " + id(erinAPI) + "/memory.md\n" +
		"Bob: " + id(memParent) + "/memory.md (your actual memory that you can update)\n"
	if got, _, _, err := bob.Load(ctx, "memory.md"); err != nil || got != without {
		t.Errorf("the index without alice: %v\n%s\nwant\n%s", err, got, without)
	}
	if _, _, _, err := bob.Load(ctx, id(aliceAPI)+"/memory.md"); err != errNotTeammate {
		t.Errorf("an excluded teammate's memory: %v", err)
	}
	if got, _, _, err := memoryOf(aliceAPI).Load(ctx, "memory.md"); err != nil || !strings.Contains(got, "Bob: "+id(memParent)) {
		t.Errorf("alice's own index still lists bob: %v\n%s", err, got)
	}
	if err := repo.IncludeTeammateMemory(ctx, memUser, memParent, alice); err != nil {
		t.Fatal(err)
	}
	if got, _, _, err := bob.Load(ctx, "memory.md"); err != nil || got != want {
		t.Errorf("the index with alice back: %v\n%s", err, got)
	}

	// Out of team two, Bob no longer reads Erin's memory, though her share
	// is still listed there.
	if err := db.Where("team_id = ? AND user_id = ?", team2, memUser).Delete(&model.TeamMember{}).Error; err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := bob.Load(ctx, id(erinAPI)+"/memory.md"); err != errNotTeammate {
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

func TestATeamWorkspacesMemoryReportsStorageFailures(t *testing.T) {
	ctrl := gomock.NewController(t)
	repo := mock_repository.NewMockRepository(ctrl)
	m := New(Deps{Repo: repo, IDs: &countingIDs{}, SharedMemory: teamparts.Parts(repo).WorkspaceMemory}, memParent, memParent, monoflake.ID(memUser).String(), model.Workspace{}).Memory()
	ctx := context.Background()
	other := monoflake.ID(31).String() + "/memory.md"

	repo.EXPECT().ListTeamPeerWorkspaces(gomock.Any(), memParent).Return(nil, errRepo)
	if _, _, _, err := m.Load(ctx, "memory.md"); err != errRepo {
		t.Errorf("the index: %v", err)
	}
	repo.EXPECT().ListTeamPeerWorkspaces(gomock.Any(), memParent).Return(nil, errRepo)
	if _, _, _, err := m.Load(ctx, other); err != errRepo {
		t.Errorf("a member's, listing: %v", err)
	}
	repo.EXPECT().ListTeamPeerWorkspaces(gomock.Any(), memParent).Return([]base.TeamWorkspacePeer{
		{TeamID: 7, TeamWorkspaceID: 8, WorkspaceID: memParent, Name: "api"}, {TeamID: 7, TeamWorkspaceID: 8, WorkspaceID: 31, Name: "api"},
	}, nil)
	repo.EXPECT().ListMemoryExclusions(gomock.Any(), memUser, memParent).Return(nil, nil)
	repo.EXPECT().CanReadWorkspaceInTeam(gomock.Any(), memUser, int64(7), int64(31)).Return(false, errRepo)
	if _, _, _, err := m.Load(ctx, other); err != errRepo {
		t.Errorf("a member's, the check: %v", err)
	}
	repo.EXPECT().ListTeamPeerWorkspaces(gomock.Any(), memParent).Return([]base.TeamWorkspacePeer{
		{TeamID: 7, TeamWorkspaceID: 8, WorkspaceID: memParent, Name: "api"}, {TeamID: 7, TeamWorkspaceID: 8, WorkspaceID: 31, Name: "api"},
	}, nil)
	repo.EXPECT().ListMemoryExclusions(gomock.Any(), memUser, memParent).Return(nil, errRepo)
	if _, _, _, err := m.Load(ctx, "memory.md"); err != errRepo {
		t.Errorf("the index, the exclusions: %v", err)
	}
	repo.EXPECT().ListTeamPeerWorkspaces(gomock.Any(), memParent).Return(nil, errRepo)
	if _, err := m.Save(ctx, "memory.md", "x", 0); err != errRepo {
		t.Errorf("a plain save of memory.md: %v", err)
	}
}

// One owner with two shared workspaces of the name is two lines, by
// workspace.
func TestATeamMemoryIndexOrdersOneOwnersWorkspaces(t *testing.T) {
	index := teamparts.Parts(mock_repository.NewMockRepository(gomock.NewController(t))).WorkspaceMemory.Index
	got := index([]addon.MemoryPeer{{WorkspaceID: 41, OwnerName: "Ann"}, {WorkspaceID: 40, OwnerName: "ann"}}, memParent)
	want := teamIndexHeader + "\nann: " + monoflake.ID(40).String() + "/memory.md\nAnn: " + monoflake.ID(41).String() + "/memory.md\n"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// Each memory saved or deleted is told to the git sync, by its owner, and a
// write that does not happen is not.
func TestWorkspaceMemoryTellsTheGitSync(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Workspace{}, &model.Memory{}); err != nil {
		t.Fatal(err)
	}
	var told []int64
	m := New(Deps{Repo: base.New(sqliteConn{db: db}), IDs: &countingIDs{},
		Changed: func(_ context.Context, userID int64) { told = append(told, userID) }}, memParent, memParent, monoflake.ID(memUser).String(), model.Workspace{}).Memory()
	ctx := context.Background()

	if _, err := m.Save(ctx, "notes.md", "x", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Save(ctx, "notes.md", "y", 7); err == nil {
		t.Fatal("a stale version saved")
	}
	if deleted, err := m.Delete(ctx, "notes.md"); err != nil || !deleted {
		t.Fatalf("delete: %v, %v", deleted, err)
	}
	if deleted, err := m.Delete(ctx, "notes.md"); err != nil || deleted {
		t.Fatalf("a second delete: %v, %v", deleted, err)
	}
	if len(told) != 2 || told[0] != memUser || told[1] != memUser {
		t.Fatalf("told %v", told)
	}
}

// A server is built for the workspace's owner, on its parent's content for a
// fork; a workspace that cannot be read is the caller's, and its own.
func TestResolveTakesAForkToItsParent(t *testing.T) {
	ctrl := gomock.NewController(t)
	repo := mock_repository.NewMockRepository(ctrl)
	owner := monoflake.ID(memUser).String()

	repo.EXPECT().SystemGetWorkspace(gomock.Any(), memFork).Return(model.Workspace{ID: memFork, UserID: memUser, ForkOfID: memParent}, nil)
	w, gotOwner, content := Resolve(context.Background(), repo, memFork, "someone")
	if w.ID != memFork || gotOwner != owner || content != memParent {
		t.Errorf("a fork: %d, %s, %d; want %d, %s, %d", w.ID, gotOwner, content, memFork, owner, memParent)
	}

	repo.EXPECT().SystemGetWorkspace(gomock.Any(), memParent).Return(model.Workspace{ID: memParent, UserID: memUser}, nil)
	if _, _, content := Resolve(context.Background(), repo, memParent, "someone"); content != memParent {
		t.Errorf("a workspace: %d, want its own", content)
	}

	repo.EXPECT().SystemGetWorkspace(gomock.Any(), memFork).Return(model.Workspace{}, errRepo)
	if _, gotOwner, content := Resolve(context.Background(), repo, memFork, "someone"); gotOwner != "someone" || content != memFork {
		t.Errorf("unreadable: %s, %d; want the caller and itself", gotOwner, content)
	}
}

// With no add-on's shared memory, another workspace's memory is neither
// read nor written, and memory.md is the workspace's own.
func TestWorkspaceMemoryWithNoSharedMemory(t *testing.T) {
	ctrl := gomock.NewController(t)
	repo := mock_repository.NewMockRepository(ctrl)
	m := New(Deps{Repo: repo, IDs: &countingIDs{}}, memParent, memParent, monoflake.ID(memUser).String(), model.Workspace{}).Memory()
	ctx := context.Background()
	other := monoflake.ID(31).String() + "/memory.md"
	if _, _, _, err := m.Load(ctx, other); err != errOtherMemory {
		t.Errorf("load another's: %v", err)
	}
	if _, err := m.Save(ctx, other, "x", 0); err != errOtherMemoryReadOnly {
		t.Errorf("save another's: %v", err)
	}
	if _, err := m.Delete(ctx, other); err != errOtherMemoryReadOnly {
		t.Errorf("delete another's: %v", err)
	}
	repo.EXPECT().GetMemory(gomock.Any(), memUser, memParent, "memory.md").Return(model.Memory{Content: "own", Version: 2}, nil)
	if content, version, found, err := m.Load(ctx, "memory.md"); err != nil || !found || content != "own" || version != 2 {
		t.Errorf("own index: %q %d %v %v", content, version, found, err)
	}
}
