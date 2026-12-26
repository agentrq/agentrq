// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/mustafaturan/monoflake"
	"gorm.io/datatypes"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func named(ids ...string) datatypes.JSON {
	out := "["
	for i, id := range ids {
		if i > 0 {
			out += ","
		}
		out += `{"id":"` + id + `"}`
	}
	return datatypes.JSON(out + "]")
}

func ownersOf(t *testing.T, r Repository, ids ...string) []int64 {
	t.Helper()
	var out []int64
	for _, id := range ids {
		owner, err := r.FlatAttachmentOwner(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, owner)
	}
	return out
}

// Each flat file is the account's that named it first, unless that cannot be
// told, and stays so whatever is written or deleted afterwards.
func TestClaimFlatAttachments(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		ctx := context.Background()
		saved := dbT0
		at := func(d time.Duration) time.Time { return saved.Add(d) }
		var (
			own      = mintedID(saved, 1) // named by its account alone
			copied   = mintedID(saved, 2) // and by another's row, written later
			replied  = mintedID(saved, 3) // by a message only
			late     = mintedID(saved, 4) // only by a row far younger than the file
			unnamed  = mintedID(saved, 5)
			appended = mintedID(saved, 6) // a file added to a task long after it was made
		)
		const (
			shared = "two-accounts" // a caller's id both used
			same   = "one-account"  // a caller's id one account used twice
			// Callers' ids as long as the server's, or written like one.
			spec  = "design-spec"
			specs = "designspecs"
		)
		mustCreate(t, db,
			&model.Task{ID: 1, UserID: 10, WorkspaceID: 1, CreatedAt: at(0), Attachments: named(own, copied, shared, same, spec, specs)},
			&model.Task{ID: 2, UserID: 20, WorkspaceID: 2, CreatedAt: at(time.Minute), Attachments: named(copied, shared, spec, specs)},
			&model.Task{ID: 3, UserID: 10, WorkspaceID: 1, CreatedAt: at(-240 * time.Hour), Attachments: named(appended, same)},
			&model.Task{ID: 4, UserID: 20, WorkspaceID: 2, CreatedAt: at(2 * flatClockSlack), Attachments: named(late)},
			&model.Task{ID: 5, UserID: 20, WorkspaceID: 2, CreatedAt: at(0), Attachments: datatypes.JSON("null")},
			&model.Message{ID: 1, TaskID: 1, UserID: 10, CreatedAt: at(time.Second), Attachments: named(replied)},
			// Lists that are not one, and ids of no flat file, are passed over.
			&model.Task{ID: 7, UserID: 20, WorkspaceID: 2, CreatedAt: at(0), Attachments: datatypes.JSON(`{}`)},
			&model.Task{ID: 8, UserID: 20, WorkspaceID: 2, CreatedAt: at(0), Attachments: named("elsewhere")},
		)
		ids := []string{own, copied, replied, late, shared, same, unnamed, appended, spec, specs}
		var files []model.FlatFile
		for _, id := range ids {
			files = append(files, model.FlatFile{ID: id, Saved: saved})
		}
		if err := r.ClaimFlatAttachments(ctx, files); err != nil {
			t.Fatal(err)
		}
		want := []int64{10, 10, 10, 0, 0, 10, 0, 10, 0, 0}
		if got := ownersOf(t, r, ids...); !slices.Equal(got, want) {
			t.Fatalf("owners %v, want %v", got, want)
		}

		// A record stands: with its row gone another's does not take the file.
		if err := db.Where("id = ?", 1).Delete(&model.Message{}).Error; err != nil {
			t.Fatal(err)
		}
		mustCreate(t, db, &model.Task{ID: 6, UserID: 20, WorkspaceID: 2, CreatedAt: at(0), Attachments: named(replied, unnamed)})
		if err := r.ClaimFlatAttachments(ctx, files); err != nil {
			t.Fatal(err)
		}
		if got := ownersOf(t, r, ids...); !slices.Equal(got, want) {
			t.Errorf("owners moved to %v", got)
		}
		if got := ownersOf(t, r, "never-recorded"); got[0] != 0 {
			t.Errorf("an unrecorded file is %d's", got[0])
		}
		if err := r.ClaimFlatAttachments(ctx, nil); err != nil {
			t.Error(err)
		}
	})
}

// A schedule's files are the account's, though the run that is left of it, or
// the date of a schedule that ran once, is long after they were written.
func TestClaimFlatAttachments_Schedules(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		ctx := context.Background()
		const day = 24 * time.Hour
		id := func(after time.Duration, seq int64) int64 {
			return int64(dbT0.Add(after).Sub(idEpoch)/time.Millisecond)<<23 | seq
		}
		var (
			fired = mintedID(dbT0, 1) // its schedule ran once, moving its date
			run   = mintedID(dbT0, 2) // only a run is left of its schedule
			both  = mintedID(dbT0, 3) // a run's, and another account's parent says so too
			old   = mintedID(dbT0, 4) // a run of a task made long after the file
			early = mintedID(dbT0, 5) // a run of an agent's schedule
			since = mintedID(dbT0, 6) // an agent's task, its parent later than tasks could have one
			gone  = mintedID(dbT0, 7) // an agent's run, its schedule deleted
		)
		var (
			// After agentParents, which is after dbT0.
			now = id(60*day, 30)
		)
		mustCreate(t, db,
			&model.Task{ID: id(0, 20), UserID: 10, WorkspaceID: 1, CreatedAt: dbT0.Add(day), Attachments: named(fired)},
			&model.Task{ID: id(day, 21), ParentID: id(0, 22), UserID: 10, WorkspaceID: 1, CreatedAt: dbT0.Add(day), Attachments: named(run)},
			&model.Task{ID: id(2*time.Hour, 23), ParentID: id(0, 24), UserID: 20, WorkspaceID: 2, CreatedAt: dbT0.Add(2 * time.Hour), Attachments: named(both)},
			&model.Task{ID: id(day, 25), ParentID: id(0, 26), UserID: 10, WorkspaceID: 1, CreatedAt: dbT0.Add(day), Attachments: named(both)},
			&model.Task{ID: id(day, 27), ParentID: id(day/2, 28), UserID: 10, WorkspaceID: 1, CreatedAt: dbT0.Add(day), Attachments: named(old)},
			&model.Task{ID: id(day, 29), ParentID: id(0, 31), UserID: 10, WorkspaceID: 1, CreatedBy: "agent", CreatedAt: dbT0.Add(day), Attachments: named(early)},
			&model.Task{ID: now, ParentID: id(0, 32), UserID: 10, WorkspaceID: 1, CreatedBy: "agent", CreatedAt: dbT0.Add(60*day + time.Second), Attachments: named(since)},
			&model.Task{ID: id(60*day, 33), ParentID: id(0, 34), UserID: 10, WorkspaceID: 1, CreatedBy: "agent", CreatedAt: dbT0.Add(60 * day), Attachments: named(gone)},
		)
		ids := []string{fired, run, both, old, early, since, gone}
		var files []model.FlatFile
		for _, f := range ids {
			files = append(files, model.FlatFile{ID: f, Saved: dbT0})
		}
		if err := r.ClaimFlatAttachments(ctx, files); err != nil {
			t.Fatal(err)
		}
		want := []int64{10, 10, 0, 0, 10, 0, 10}
		if got := ownersOf(t, r, ids...); !slices.Equal(got, want) {
			t.Errorf("owners %v, want %v", got, want)
		}
	})
}

// A deleted account's flat files are queued by their record, not by what its
// rows name, and are then nobody's.
func TestClearDeletedAccount_RemovesOnlyItsOwnFlatFiles(t *testing.T) {
	forEachStore(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		ctx := context.Background()
		mustCreate(t, db,
			&model.User{ID: 10, Email: "a"},
			&model.Workspace{ID: 100, UserID: 10},
			// It names another account's file, which is not its to remove.
			&model.Task{ID: 7, UserID: 10, WorkspaceID: 100, Attachments: named("theirs")},
			&model.FlatAttachment{ID: "mine", UserID: 10},
			&model.FlatAttachment{ID: "theirs", UserID: 20},
		)
		if _, err := deleteWhole(r, 10, dbT0); err != nil {
			t.Fatal(err)
		}
		files, err := r.ListDeletedFiles(ctx, model.FileStoreAttachments, "", 100)
		if err != nil {
			t.Fatal(err)
		}
		var keys []string
		for _, f := range files {
			keys = append(keys, f.StorageKey)
		}
		if !slices.Contains(keys, "mine") || slices.Contains(keys, "theirs") {
			t.Errorf("queued %v", keys)
		}
		if got := ownersOf(t, r, "mine", "theirs"); !slices.Equal(got, []int64{0, 20}) {
			t.Errorf("owners %v", got)
		}
	})
}

// A read that fails records nothing: better unavailable than another's.
func TestClaimFlatAttachments_Failures(t *testing.T) {
	ctx := context.Background()
	files := []model.FlatFile{{ID: "00000000001", Saved: dbT0}}
	broken := errors.New("broken")
	for name, breakIt := range map[string]func(*gorm.DB) error{
		"the records":  func(db *gorm.DB) error { return db.Migrator().DropTable(&model.FlatAttachment{}) },
		"the tasks":    func(db *gorm.DB) error { return db.Migrator().DropTable(&model.Task{}) },
		"the removals": func(db *gorm.DB) error { return db.Migrator().DropTable(&model.DeletedFile{}) },
		"the rows": func(db *gorm.DB) error {
			return db.Callback().Row().Before("gorm:row").Register("test:fail", func(tx *gorm.DB) { _ = tx.AddError(broken) })
		},
		"a row": func(db *gorm.DB) error {
			return db.Exec("INSERT INTO tasks (id, user_id, created_at) VALUES (1, 2, 'not a time')").Error
		},
	} {
		db := openSharedDB(t, sqlite.Open("file:"+filepath.Join(t.TempDir(), "a.db")))
		migrateAll(t, db)
		if err := breakIt(db); err != nil {
			t.Fatal(err)
		}
		if err := New(&mockDB{db: db}).ClaimFlatAttachments(ctx, files); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// The deletion is undone when the records cannot be read or written, so no
// account goes with its old files left behind.
func TestClearDeletedAccount_FlatRecordFailures(t *testing.T) {
	eachStore(t, testClearDeletedAccount_FlatRecordFailures)
}

func testClearDeletedAccount_FlatRecordFailures(t *testing.T, in func(*gorm.DB, Repository) Repository) {
	broken := errors.New("broken")
	for _, op := range []string{"query", "update"} {
		db := openSharedDB(t, sqlite.Open("file:"+filepath.Join(t.TempDir(), "a.db")))
		migrateAll(t, db)
		if err := db.AutoMigrate(&model.User{}); err != nil {
			t.Fatal(err)
		}
		r := in(db, New(&mockDB{db: db}))
		mustCreate(t, db, &model.User{ID: 10, Email: "a"}, &model.FlatAttachment{ID: "mine", UserID: 10})
		ctx := context.Background()
		if err := r.DeleteAccount(ctx, 10, dbT0); err != nil {
			t.Fatal(err)
		}
		fail := func(tx *gorm.DB) {
			if tx.Statement.Table == "flat_attachments" {
				_ = tx.AddError(broken)
			}
		}
		var err error
		if op == "query" {
			err = db.Callback().Query().Before("gorm:query").Register("test:fail", fail)
		} else {
			err = db.Callback().Update().Before("gorm:update").Register("test:fail", fail)
		}
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.ClearDeletedAccount(ctx, 10, dbT0); !errors.Is(err, broken) {
			t.Errorf("%s: %v", op, err)
		}
	}
}

// mintedID is an id the server would have given a file written at when.
func mintedID(when time.Time, seq int64) string {
	return monoflake.ID(when.Sub(idEpoch).Milliseconds()<<23 | seq).String()
}

// A removal a deleted account still awaited was queued under the task's key,
// which used to take the flat file along: it is queued by its own name, unless
// somebody's row still names it.
func TestClaimFlatAttachments_QueuesWhatADeletedAccountAwaits(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		ctx := context.Background()
		mustCreate(t, db,
			&model.Task{ID: 1, UserID: 20, WorkspaceID: 2, CreatedAt: dbT0, Attachments: named("kept")},
			&model.DeletedFile{Store: model.FileStoreAttachments, StorageKey: "w-a/b/left", CreatedAt: dbT0},
			&model.DeletedFile{Store: model.FileStoreAttachments, StorageKey: "w-a/b/kept", CreatedAt: dbT0},
			&model.DeletedFile{Store: model.FileStoreAttachments, StorageKey: "w-a/b/nofile", CreatedAt: dbT0},
			&model.DeletedFile{Store: model.FileStoreSkills, StorageKey: "w-a/b/other", CreatedAt: dbT0},
		)
		var files []model.FlatFile
		for _, id := range []string{"left", "kept", "other"} {
			files = append(files, model.FlatFile{ID: id, Saved: dbT0})
		}
		if err := r.ClaimFlatAttachments(ctx, files); err != nil {
			t.Fatal(err)
		}
		queued, err := r.ListDeletedFiles(ctx, model.FileStoreAttachments, "", 100)
		if err != nil {
			t.Fatal(err)
		}
		var keys []string
		for _, f := range queued {
			keys = append(keys, f.StorageKey)
		}
		if want := []string{"left", "w-a/b/kept", "w-a/b/left", "w-a/b/nofile"}; !slices.Equal(keys, want) {
			t.Errorf("queued %v, want %v", keys, want)
		}
	})
}

func TestCountRuns(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		mustCreate(t, db,
			&model.Task{ID: 1, UserID: 10, WorkspaceID: 1},
			&model.Task{ID: 2, ParentID: 1, UserID: 10, WorkspaceID: 2, CreatedAt: dbT0},
			&model.Task{ID: 3, ParentID: 1, UserID: 20, WorkspaceID: 3, CreatedAt: dbT0.Add(time.Minute)},
		)
		n, err := r.CountRuns(context.Background(), 1, 10)
		if err != nil || n != 1 {
			t.Errorf("%d runs, %v: want the account's one, wherever it is", n, err)
		}
	})
}

func TestCheckTaskOwner(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		mustCreate(t, db, &model.Task{ID: 1, UserID: 10, WorkspaceID: 1}, &model.Task{ID: 2, UserID: 20, WorkspaceID: 2})
		for id, want := range map[int64]error{1: nil, 2: ErrNotFound, 3: ErrNotFound} {
			if err := r.CheckTaskOwner(context.Background(), id, 10); !errors.Is(err, want) {
				t.Errorf("task %d: %v, want %v", id, err, want)
			}
		}
	})
}

// Only a run holds its schedule back: a task filed under it is dated off the
// minute.
func TestSystemCheckTaskExists(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		minute := time.Date(2026, 1, 1, 9, 30, 0, 0, time.UTC)
		filed := &model.Task{ID: 1, UserID: 10, WorkspaceID: 1, ParentID: 9, Status: "notstarted", CreatedAt: minute.Add(time.Millisecond)}
		mustCreate(t, db, filed)
		for _, want := range []bool{false, true} {
			got, err := r.SystemCheckTaskExists(context.Background(), 1, 9, "notstarted")
			if err != nil || got != want {
				t.Errorf("a run exists: %v, %v, want %v", got, err, want)
			}
			if !want {
				mustCreate(t, db, &model.Task{ID: 2, UserID: 10, WorkspaceID: 1, ParentID: 9, Status: "notstarted", CreatedAt: minute})
			}
		}
	})
}

// Two servers starting on one database at once both record the older files.
func TestClaimFlatAttachments_TwoStartsAtOnce(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		if db.Name() != "postgres" {
			t.Skip("SQLite takes one writer at a time")
		}
		migrateAll(t, db)
		var files []model.FlatFile
		var queued []model.DeletedFile
		for i := range 2000 {
			id := mintedID(dbT0, int64(i))
			files = append(files, model.FlatFile{ID: id, Saved: dbT0})
			queued = append(queued, model.DeletedFile{Store: model.FileStoreAttachments, StorageKey: "w-a/b/" + id, CreatedAt: dbT0})
		}
		for range 5 {
			for _, m := range []any{&model.FlatAttachment{}, &model.DeletedFile{}} {
				if err := db.Where("1 = 1").Delete(m).Error; err != nil {
					t.Fatal(err)
				}
			}
			if err := db.CreateInBatches(queued, 500).Error; err != nil {
				t.Fatal(err)
			}
			errs := make(chan error, 2)
			for range 2 {
				go func() { errs <- r.ClaimFlatAttachments(context.Background(), files) }()
			}
			if err := errors.Join(<-errs, <-errs); err != nil {
				t.Fatal(err)
			}
		}
	})
}
