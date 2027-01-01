// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// keptWithoutWorkspace are the tables whose rows stay when the workspace they
// name is deleted, and why. Every other table's go with it.
var keptWithoutWorkspace = map[string]string{
	"TaskLatency":        "statistics: the stats page shows a deleted workspace's",
	"HourlyTaskLatency":  "statistics",
	"DailyTaskLatency":   "statistics",
	"MonthlyTaskLatency": "statistics",
	"Telemetry":          "statistics",
	"HourlyTelemetry":    "statistics",
	"DailyTelemetry":     "statistics",
	"MonthlyTelemetry":   "statistics",
	"Session":            "an agent's process, which may still run: its row goes when it ends",
	"Skill":              "the account's: only one from before skills were names a workspace, until the startup moves it",
	"PanoFile":           "its doc's, which is the account's: it names who added it",
	"PanoComment":        "its doc's, which is the account's: it names who wrote it",
}

// keptAfterMerge are those of keptWithoutWorkspace whose rows still name a
// fork once it is merged. The statistics are the parent's then.
var keptAfterMerge = []string{"Session", "Skill", "PanoFile", "PanoComment"}

// modelName is the name of m's model.
func modelName(m any) string { return reflect.TypeOf(m).Elem().Name() }

// A deleted workspace takes the rows of every table that names it, but those
// kept on purpose, and no other workspace's. A new table is in one of the two
// groups, or this fails.
func TestDeleteWorkspace_LeavesOnlyWhatIsKeptOnPurpose(t *testing.T) {
	forEachResetDB(t, func(t *testing.T, db *gorm.DB, repo Repository) {
		seedNaming(t, db, rsOther, 1000)
		if _, err := repo.DeleteWorkspace(context.Background(), rsOld, rsUser); err != nil {
			t.Fatal(err)
		}
		for _, m := range workspaceIDTables {
			want := int64(0)
			if keptWithoutWorkspace[modelName(m)] != "" {
				want = 1
			}
			if got := countIn(t, db, m, rsOld); got != want {
				t.Errorf("%d rows of %s name the deleted workspace, want %d: delete them in deleteWorkspaceRows, or say in keptWithoutWorkspace why they stay", got, modelName(m), want)
			}
			if got := countIn(t, db, m, rsOther); got != 1 {
				t.Errorf("%d rows of %s name the other workspace, want its 1", got, modelName(m))
			}
		}
	})
}

// A merged fork leaves nothing naming it but what is kept on purpose, and
// its parent keeps its own.
func TestMergeForkIntoParent_LeavesOnlyWhatIsKeptOnPurpose(t *testing.T) {
	forEachResetDB(t, func(t *testing.T, db *gorm.DB, repo Repository) {
		seedNaming(t, db, rsFork, 1000)
		if err := db.Model(&model.Task{}).Where("workspace_id = ?", rsFork).UpdateColumn("status", "completed").Error; err != nil {
			t.Fatal(err)
		}
		if _, err := repo.MergeForkIntoParent(context.Background(), rsFork, rsOld); err != nil {
			t.Fatal(err)
		}
		kept := map[string]bool{}
		for _, name := range keptAfterMerge {
			kept[name] = true
		}
		for _, m := range workspaceIDTables {
			want := int64(0)
			if kept[modelName(m)] {
				want = 1
			}
			if got := countIn(t, db, m, rsFork); got != want {
				t.Errorf("%d rows of %s name the merged fork, want %d", got, modelName(m), want)
			}
			if got := countIn(t, db, m, rsOld); got == 0 {
				t.Errorf("no row of %s names the parent any more", modelName(m))
			}
		}
	})
}

// An agent still running saves nothing for a workspace that is gone, nor for
// another account's.
func TestSaveMemory_WithoutItsWorkspace(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		raceSeed(t, db)
		ctx := context.Background()
		if _, err := r.SaveMemory(ctx, memory(1, raceUser, raceWS, "memory.md", "one")); err != nil {
			t.Fatal(err)
		}
		if _, err := r.SaveMemory(ctx, memory(2, raceUser+1, raceWS, "memory.md", "theirs")); !errors.Is(err, ErrWorkspaceGone) {
			t.Errorf("a save into another account's workspace: %v, want ErrWorkspaceGone", err)
		}
		if _, err := r.DeleteWorkspace(ctx, raceWS, raceUser); err != nil {
			t.Fatal(err)
		}
		for version, name := range []string{"new.md", "memory.md"} {
			m := memory(3, raceUser, raceWS, name, "two")
			m.Version = int64(version)
			if _, err := r.SaveMemory(ctx, m); !errors.Is(err, ErrWorkspaceGone) || errors.Is(err, ErrNotFound) {
				t.Errorf("a save at version %d: %v, want ErrWorkspaceGone", version, err)
			}
		}
		if n := countRows(db, &model.Memory{}, "1 = 1"); n != 0 {
			t.Errorf("%d memories left", n)
		}
	})
}

// A save changes nothing of the workspace it holds.
func TestSaveMemory_LeavesTheWorkspaceAsItWas(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		raceSeed(t, db)
		var before, after model.Workspace
		if err := db.Take(&before, raceWS).Error; err != nil {
			t.Fatal(err)
		}
		if _, err := r.SaveMemory(context.Background(), memory(1, raceUser, raceWS, "memory.md", "one")); err != nil {
			t.Fatal(err)
		}
		if err := db.Take(&after, raceWS).Error; err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(after, before) {
			t.Errorf("the workspace is %+v, was %+v", after, before)
		}
	})
}

// Whichever comes first, a memory being saved and its workspace's deletion
// wait for each other, and no memory is left.
func TestSaveMemoryAndWorkspaceDeletion(t *testing.T) {
	save := func(ctx context.Context, r Repository) error {
		_, err := r.SaveMemory(ctx, memory(1, raceUser, raceWS, "memory.md", "late"))
		return err
	}
	remove := func(ctx context.Context, r Repository) error {
		_, err := r.DeleteWorkspace(ctx, raceWS, raceUser)
		return err
	}
	for name, tc := range map[string]struct {
		kind, table   string
		first, second func(context.Context, Repository) error
		wantSecond    error
	}{
		"the save first":     {"create", "memories", save, remove, nil},
		"the deletion first": {"delete", "workspaces", remove, save, ErrWorkspaceGone},
	} {
		t.Run(name, func(t *testing.T) {
			forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
				raceSeed(t, db)
				ctx, p := paused(tc.kind, tc.table)
				inTurn(t, p, func() {
					if err := tc.first(ctx, r); err != nil {
						t.Errorf("the first: %v", err)
					}
				}, func() {
					if err := tc.second(context.Background(), r); !errors.Is(err, tc.wantSecond) {
						t.Errorf("the second: %v, want %v", err, tc.wantSecond)
					}
				})
				if n := countRows(db, &model.Memory{}, "1 = 1"); n != 0 {
					t.Errorf("%d memories left", n)
				}
			})
		})
	}
}

// An account being emptied sees one moment: a memory saved after it is found
// all the same.
func TestSaveMemoryAndEmptyAccount(t *testing.T) {
	forEachKept(t, func(t *testing.T, db *gorm.DB, r Repository) {
		seedTwo(t, db)
		pauses(t, db)
		var w model.Workspace
		if err := db.Where("user_id = ?", delUser).Order("id").First(&w).Error; err != nil {
			t.Fatal(err)
		}
		ctx, p := paused("create", "memories")
		inTurn(t, p, func() {
			if _, err := r.SaveMemory(ctx, memory(990001, delUser, w.ID, "late.md", "late")); err != nil {
				t.Errorf("save: %v", err)
			}
		}, func() {
			if _, err := r.EmptyAccount(context.Background(), delUser, time.Now(), due); err != nil {
				t.Errorf("empty: %v", err)
			}
		})
		if n := countRows(db, &model.Memory{}, "user_id = ?", delUser); n != 0 {
			t.Errorf("%d memories left", n)
		}
	})
}

// seedOrphans is a live workspace, an archived one and a fork, each with a
// memory, the fork's its parent's, and n memories of a workspace that is gone.
func seedOrphans(t *testing.T, db *gorm.DB, n int) {
	t.Helper()
	migrateAll(t, db)
	mustCreate(t, db,
		&model.Workspace{ID: 1, UserID: raceUser, Name: "live"},
		&model.Workspace{ID: 2, UserID: raceUser, Name: "archived", ArchivedAt: &dbT0},
		&model.Workspace{ID: 3, UserID: raceUser, Name: "fork", ForkOfID: 1},
	)
	kept := []model.Memory{memory(1, raceUser, 1, "memory.md", "kept"), memory(2, raceUser, 2, "memory.md", "kept")}
	if err := db.Create(&kept).Error; err != nil {
		t.Fatal(err)
	}
	orphans := make([]model.Memory, n)
	for i := range orphans {
		orphans[i] = memory(int64(100+i), raceUser+int64(i%2), 99, fmt.Sprintf("m-%d.md", i), "left behind")
	}
	if err := db.Create(&orphans).Error; err != nil {
		t.Fatal(err)
	}
}

// Only a memory whose workspace has no row goes, oldest first and no more than
// asked for, and what is returned names it without its text.
func TestSystemDeleteOrphanedMemories(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		seedOrphans(t, db, 5)
		var got []int64
		for _, want := range []int{3, 2, 0} {
			gone, err := r.SystemDeleteOrphanedMemories(context.Background(), 3)
			if err != nil || len(gone) != want {
				t.Fatalf("deleted %d, %v, want %d", len(gone), err, want)
			}
			for _, m := range gone {
				got = append(got, m.ID)
				if m.WorkspaceID != 99 || m.UserID == 0 || m.Name == "" || m.Content != "" {
					t.Errorf("returned %+v", m)
				}
			}
		}
		if !slices.Equal(got, []int64{100, 101, 102, 103, 104}) {
			t.Errorf("deleted %v", got)
		}
		if n := countRows(db, &model.Memory{}, "content = ?", "kept"); n != 2 {
			t.Errorf("%d memories of workspaces that are there, want 2", n)
		}
	})
}

// A workspace given another id keeps its memories, one saved under the old id
// since included.
func TestSystemDeleteOrphanedMemories_AfterAnIDReset(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		seedOrphans(t, db, 1)
		if _, err := r.ResetWorkspaceID(context.Background(), 1, 11, raceUser); err != nil {
			t.Fatal(err)
		}
		late := memory(50, raceUser, 1, "late.md", "saved by an earlier version")
		mustCreate(t, db, &late)
		if gone, err := r.SystemDeleteOrphanedMemories(context.Background(), 10); err != nil || len(gone) != 1 {
			t.Errorf("deleted %v, %v, want the 1 left behind", gone, err)
		}
		if n := countRows(db, &model.Memory{}, "workspace_id = ?", 11); n != 1 {
			t.Errorf("%d memories under the new id, want 1", n)
		}
		if n := countRows(db, &model.Memory{}, "id = ?", late.ID); n != 1 {
			t.Error("the memory saved under the old id is gone")
		}
	})
}

// Servers that start together delete each memory once between them.
func TestSystemDeleteOrphanedMemories_SeveralAtOnce(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		const orphans, servers = 200, 4
		seedOrphans(t, db, orphans)
		var deleted atomic.Int64
		var wg sync.WaitGroup
		for range servers {
			wg.Go(func() {
				for {
					gone, err := r.SystemDeleteOrphanedMemories(context.Background(), 10)
					if err != nil {
						t.Error(err)
						return
					}
					deleted.Add(int64(len(gone)))
					if len(gone) == 0 {
						return
					}
				}
			})
		}
		wg.Wait()
		if n := deleted.Load(); n != orphans {
			t.Errorf("%d deleted between them, want %d", n, orphans)
		}
		if n := countRows(db, &model.Memory{}, "1 = 1"); n != 2 {
			t.Errorf("%d memories left, want the 2 of workspaces that are there", n)
		}
	})
}

// A delete that fails deletes nothing, and says so.
func TestSystemDeleteOrphanedMemories_Fails(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		seedOrphans(t, db, 2)
		refused := errors.New("refused")
		if err := db.Callback().Delete().Before("gorm:delete").Register("test:refuse", func(tx *gorm.DB) { _ = tx.AddError(refused) }); err != nil {
			t.Fatal(err)
		}
		if gone, err := r.SystemDeleteOrphanedMemories(context.Background(), 10); !errors.Is(err, refused) || gone != nil {
			t.Errorf("got %v, %v, want the refusal alone", gone, err)
		}
		if n := countRows(db, &model.Memory{}, "workspace_id = ?", 99); n != 2 {
			t.Errorf("%d left, want both", n)
		}
	})
}

// On SQLite with an operator's own pragmas, a transaction that reads first is
// refused at once when another writes before it does: the sweep writes first.
func TestSystemDeleteOrphanedMemories_BesideAnotherWriter(t *testing.T) {
	path := "file:" + filepath.Join(t.TempDir(), "own.db") + ownPragmas
	db, other := openSharedDB(t, sqlite.Open(path)), openSharedDB(t, sqlite.Open(path))
	seedOrphans(t, db, 1)
	wrote := make(chan error, 1)
	if err := db.Callback().Query().After("gorm:query").Register("test:write", func(tx *gorm.DB) {
		if tx.Statement.Table != "memories" || tx.DryRun {
			return
		}
		go func() { wrote <- other.Create(&model.Workspace{ID: 7, UserID: raceUser, Name: "new"}).Error }()
		time.Sleep(200 * time.Millisecond) // time to commit, if nothing holds it
	}); err != nil {
		t.Fatal(err)
	}
	if gone, err := New(&mockDB{db: db}).SystemDeleteOrphanedMemories(context.Background(), 10); err != nil || len(gone) != 1 {
		t.Errorf("deleted %v, %v, want 1", gone, err)
	}
	if err := <-wrote; err != nil {
		t.Errorf("the other writer: %v", err)
	}
}

// Whichever statement fails is passed on.
func TestSystemDeleteOrphanedMemories_ATableAway(t *testing.T) {
	for _, away := range []any{&model.Memory{}, &model.WorkspaceIDReset{}} {
		forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
			seedOrphans(t, db, 1)
			if err := db.Migrator().DropTable(away); err != nil {
				t.Fatal(err)
			}
			if _, err := r.SystemDeleteOrphanedMemories(context.Background(), 10); err == nil {
				t.Errorf("no error without %T", away)
			}
		})
	}
}
