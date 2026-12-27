// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentworkspace

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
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

// memoryOf is ws's memory as the app builds it: under the workspace's owner,
// and its parent's for a fork.
func memoryOf(t *testing.T, repo base.Repository, ids *countingIDs, ws int64) Memory {
	t.Helper()
	w, err := repo.SystemGetWorkspace(context.Background(), ws)
	if err != nil {
		t.Fatal(err)
	}
	return New(Deps{Repo: repo, IDs: ids}, ws, w.ContentID(), monoflake.ID(w.UserID).String(), w).Memory()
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
	repo.EXPECT().SystemGetWorkspace(gomock.Any(), gomock.Any()).Return(model.Workspace{}, nil).AnyTimes()
	m := New(Deps{Repo: repo, IDs: &countingIDs{}}, memParent, memParent, monoflake.ID(memUser).String(), model.Workspace{}).Memory()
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

// sharedMemory is an add-on's WorkspaceMemory for workspace memParent of
// memUser: its peers are memParent and Alice's 31, whose memory reads as
// Alice's; 32 is no peer. err fails every read.
type sharedMemory struct {
	err error
}

const (
	sharedAlice     = int64(1001)
	sharedAlicesWS  = int64(31)
	sharedStranger  = int64(32)
	sharedNotPeer   = "not a peer"
	sharedReadOnly  = "read-only"
	sharedIndexHead = "the index:"
)

func (s sharedMemory) parts() *addon.WorkspaceMemory {
	return &addon.WorkspaceMemory{
		Peers: func(_ context.Context, userID, workspaceID int64) ([]addon.MemoryPeer, error) {
			if userID != memUser || workspaceID != memParent {
				return nil, nil
			}
			return []addon.MemoryPeer{{WorkspaceID: memParent, UserID: memUser, OwnerName: "Bob"}, {WorkspaceID: sharedAlicesWS, UserID: sharedAlice, OwnerName: "Alice"}}, s.err
		},
		Index: func(peers []addon.MemoryPeer, own int64) string {
			out := sharedIndexHead
			for _, p := range peers {
				out += " " + monoflake.ID(p.WorkspaceID).String()
				if p.WorkspaceID == own {
					out += "*"
				}
			}
			return out
		},
		Readable: func(_ context.Context, userID, workspaceID, peerID int64) (addon.MemoryPeer, error) {
			if s.err != nil {
				return addon.MemoryPeer{}, s.err
			}
			if userID != memUser || workspaceID != memParent || peerID != sharedAlicesWS {
				return addon.MemoryPeer{}, addon.ErrNotFound
			}
			return addon.MemoryPeer{WorkspaceID: sharedAlicesWS, UserID: sharedAlice, OwnerName: "Alice"}, nil
		},
		NotPeer:    sharedNotPeer,
		ReadOnly:   sharedReadOnly,
		IndexBuilt: func(own string) string { return "save " + own + " instead" },
	}
}

// With an add-on's shared memory, memory.md is the index it builds of the
// workspace's peers, at a version no save takes, and is never saved: a
// plain save names the agent's own to save instead. A peer's memory reads
// as its owner's, by its workspace's id, only while the add-on allows, and
// never writes; the agent's own still reads and writes, plainly or by its
// own id. A workspace with no peers keeps its own memory.md.
func TestASharedMemoryIsTheAddOnsIndexOfPeers(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Workspace{}, &model.Memory{}); err != nil {
		t.Fatal(err)
	}
	const dave, daveAPI = int64(1004), int64(34)
	for _, r := range []any{
		&model.Workspace{ID: memParent, UserID: memUser, Name: "api"},
		&model.Workspace{ID: memFork, UserID: memUser, Name: "api fork", ForkOfID: memParent},
		&model.Workspace{ID: sharedAlicesWS, UserID: sharedAlice, Name: "API"},
		&model.Workspace{ID: daveAPI, UserID: dave, Name: "api"},
		&model.Memory{ID: 300, UserID: memUser, WorkspaceID: memParent, Name: "memory.md", Content: "mine"},
		&model.Memory{ID: 301, UserID: sharedAlice, WorkspaceID: sharedAlicesWS, Name: "memory.md", Content: "alice's"},
		&model.Memory{ID: 302, UserID: dave, WorkspaceID: daveAPI, Name: "memory.md", Content: "dave's"},
	} {
		if err := db.Create(r).Error; err != nil {
			t.Fatal(err)
		}
	}
	repo := base.New(sqliteConn{db: db})
	ctx := context.Background()
	shared := sharedMemory{}.parts()
	memoryOf := func(ws int64) Memory {
		w, err := repo.SystemGetWorkspace(ctx, ws)
		if err != nil {
			t.Fatal(err)
		}
		return New(Deps{Repo: repo, IDs: &countingIDs{}, SharedMemory: shared}, ws, w.ContentID(), monoflake.ID(w.UserID).String(), w).Memory()
	}
	id := func(ws int64) string { return monoflake.ID(ws).String() }
	bob, fork := memoryOf(memParent), memoryOf(memFork)

	want := sharedIndexHead + " " + id(memParent) + "* " + id(sharedAlicesWS)
	for _, m := range []Memory{bob, fork} {
		if got, version, found, err := m.Load(ctx, "memory.md"); err != nil || !found || got != want || version != entity.BuiltMemoryVersion {
			t.Fatalf("the index: %v %v %d %q, want %q", found, err, version, got, want)
		}
	}
	if _, err := fork.Save(ctx, "memory.md", "x", 0); err == nil || err.Error() != "save "+id(memParent)+"/memory.md instead" {
		t.Errorf("a plain save of the index: %v", err)
	}
	_, version, _, _ := bob.Load(ctx, id(memParent)+"/memory.md")
	if v, err := bob.Save(ctx, id(memParent)+"/memory.md", "mine", version); err != nil || v != version+1 {
		t.Errorf("the agent's own memory.md by its id: %d %v", v, err)
	}
	if got, _, found, err := bob.Load(ctx, id(sharedAlicesWS)+"/memory.md"); err != nil || !found || got != "alice's" {
		t.Errorf("a peer's memory: %q %v %v", got, found, err)
	}
	if _, _, found, err := bob.Load(ctx, id(sharedAlicesWS)+"/never.md"); err != nil || found {
		t.Errorf("a peer's memory never written: %v %v", found, err)
	}
	if got, _, found, err := bob.Load(ctx, id(memParent)+"/memory.md"); err != nil || !found || got != "mine" {
		t.Errorf("the agent's own memory by its id: %q %v %v", got, found, err)
	}
	for _, other := range []int64{sharedStranger, daveAPI} {
		if _, _, _, err := bob.Load(ctx, id(other)+"/memory.md"); err == nil || err.Error() != sharedNotPeer {
			t.Errorf("workspace %d is no peer: %v", other, err)
		}
	}
	if _, err := bob.Save(ctx, id(sharedAlicesWS)+"/memory.md", "x", 0); err == nil || err.Error() != sharedReadOnly {
		t.Errorf("save to a peer's: %v", err)
	}
	if _, err := bob.Delete(ctx, id(sharedAlicesWS)+"/memory.md"); err == nil || err.Error() != sharedReadOnly {
		t.Errorf("delete a peer's: %v", err)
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

	// With no peers, memory.md is the workspace's own.
	daves := memoryOf(daveAPI)
	got, version, found, err := daves.Load(ctx, "memory.md")
	if err != nil || !found || got != "dave's" {
		t.Errorf("a workspace with no peers: %q %v %v", got, found, err)
	}
	if v, err := daves.Save(ctx, "memory.md", "dave's too", version); err != nil || v != version+1 {
		t.Errorf("a plain save with no peers: %d %v", v, err)
	}
}

// A shared memory's failed reads are the agent's errors.
func TestASharedMemoryReportsItsFailures(t *testing.T) {
	repo := mock_repository.NewMockRepository(gomock.NewController(t))
	repo.EXPECT().SystemGetWorkspace(gomock.Any(), gomock.Any()).Return(model.Workspace{}, nil).AnyTimes()
	m := New(Deps{Repo: repo, IDs: &countingIDs{}, SharedMemory: sharedMemory{err: errRepo}.parts()}, memParent, memParent, monoflake.ID(memUser).String(), model.Workspace{}).Memory()
	ctx := context.Background()
	if _, _, _, err := m.Load(ctx, "memory.md"); err != errRepo {
		t.Errorf("the index: %v", err)
	}
	if _, _, _, err := m.Load(ctx, monoflake.ID(sharedAlicesWS).String()+"/memory.md"); err != errRepo {
		t.Errorf("a peer's: %v", err)
	}
	if _, err := m.Save(ctx, "memory.md", "x", 0); err != errRepo {
		t.Errorf("a plain save of memory.md: %v", err)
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

// Whether the workspace is a supervisor is read at each ask; one that cannot
// be read is not, so its agent asks the human first.
func TestSupervisorIsReadAsItIsNow(t *testing.T) {
	repo := mock_repository.NewMockRepository(gomock.NewController(t))
	c := New(Deps{Repo: repo}, memFork, memParent, monoflake.ID(memUser).String(), model.Workspace{})
	for _, tc := range []struct {
		is   bool
		err  error
		want bool
	}{{true, nil, true}, {false, nil, false}, {true, errRepo, false}} {
		repo.EXPECT().IsSupervisorWorkspace(gomock.Any(), memFork, memUser).Return(tc.is, tc.err)
		if got := c.Supervisor(context.Background()); got != tc.want {
			t.Errorf("answered %v, %v: %v, want %v", tc.is, tc.err, got, tc.want)
		}
	}
}

// With no add-on's shared memory, another workspace's memory is neither
// read nor written, and memory.md is the workspace's own.
func TestWorkspaceMemoryWithNoSharedMemory(t *testing.T) {
	ctrl := gomock.NewController(t)
	repo := mock_repository.NewMockRepository(ctrl)
	repo.EXPECT().SystemGetWorkspace(gomock.Any(), gomock.Any()).Return(model.Workspace{}, nil).AnyTimes()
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

// An archived workspace's memory is read and never changed.
func TestAnArchivedWorkspacesMemoryIsReadOnly(t *testing.T) {
	ctrl := gomock.NewController(t)
	repo := mock_repository.NewMockRepository(ctrl)
	c := New(Deps{Repo: repo, IDs: &countingIDs{}}, memParent, memParent, monoflake.ID(memUser).String(), model.Workspace{})
	ctx := context.Background()
	at := time.Now()
	repo.EXPECT().SystemGetWorkspace(gomock.Any(), memParent).Return(model.Workspace{ID: memParent, ArchivedAt: &at}, nil).AnyTimes()
	repo.EXPECT().GetMemory(gomock.Any(), memUser, memParent, "memory.md").Return(model.Memory{Content: "kept", Version: 2}, nil)

	if got, _, found, err := c.Memory().Load(ctx, "memory.md"); err != nil || !found || got != "kept" {
		t.Errorf("load: %q, %v", got, err)
	}
	if _, err := c.Memory().Save(ctx, "memory.md", "new", 2); !errors.Is(err, entity.ErrWorkspaceArchived) {
		t.Errorf("save: %v", err)
	}
	if _, err := c.Memory().Delete(ctx, "memory.md"); !errors.Is(err, entity.ErrWorkspaceArchived) {
		t.Errorf("delete: %v", err)
	}
}

// A workspace that cannot be read is judged by what it was when its server
// started.
func TestWritableByTheStartedRowWhenItCannotBeRead(t *testing.T) {
	ctrl := gomock.NewController(t)
	repo := mock_repository.NewMockRepository(ctrl)
	repo.EXPECT().SystemGetWorkspace(gomock.Any(), memParent).Return(model.Workspace{}, errRepo).Times(3)
	at := time.Now()
	owner := monoflake.ID(memUser).String()
	for started, want := range map[*time.Time]error{nil: nil, &at: entity.ErrWorkspaceArchived} {
		c := New(Deps{Repo: repo}, memParent, memParent, owner, model.Workspace{ArchivedAt: started})
		if err := c.Writable(context.Background(), false); err != want {
			t.Errorf("%v: %v", started, err)
		}
	}
	// The stricter of the two: its server may have been told since.
	c := New(Deps{Repo: repo}, memParent, memParent, owner, model.Workspace{})
	if err := c.Writable(context.Background(), true); err != entity.ErrWorkspaceArchived {
		t.Errorf("told since: %v", err)
	}
}

// Unlike Writable, Archived says when the workspace cannot be read.
func TestArchivedSaysWhenItWasTakenOut(t *testing.T) {
	at := time.Now()
	repo := mock_repository.NewMockRepository(gomock.NewController(t))
	c := New(Deps{Repo: repo}, memParent, memParent, monoflake.ID(memUser).String(), model.Workspace{})
	for _, tt := range []struct {
		row   model.Workspace
		err   error
		now   bool
		until time.Time
	}{
		{row: model.Workspace{}},
		{row: model.Workspace{ArchivedAt: &at}, now: true},
		{row: model.Workspace{UnarchivedAt: &at}, until: at},
		{err: errRepo},
	} {
		repo.EXPECT().SystemGetWorkspace(gomock.Any(), memParent).Return(tt.row, tt.err)
		if now, until, err := c.Archived(context.Background()); now != tt.now || !until.Equal(tt.until) || err != tt.err {
			t.Errorf("%+v: %v, %v, %v", tt, now, until, err)
		}
	}
}

func TestRulesAreTheStoredOnes(t *testing.T) {
	repo := mock_repository.NewMockRepository(gomock.NewController(t))
	c := New(Deps{Repo: repo}, memParent, memParent, monoflake.ID(memUser).String(), model.Workspace{})
	for _, tt := range []struct {
		row  model.Workspace
		err  error
		want []string
	}{
		{row: model.Workspace{}},
		{row: model.Workspace{AutoAllowedTools: []byte(`["Bash"]`)}, want: []string{"Bash"}},
		{err: errRepo},
	} {
		repo.EXPECT().SystemGetWorkspace(gomock.Any(), memParent).Return(tt.row, tt.err)
		if rules, err := c.Rules(context.Background()); !slices.Equal(rules, tt.want) || err != tt.err {
			t.Errorf("%+v: %v, %v", tt, rules, err)
		}
	}
}
