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
		const (
			own      = "00000000001"  // named by its account alone
			copied   = "00000000002"  // and by another's row, written later
			replied  = "00000000003"  // by a message only
			late     = "00000000004"  // only by a row far younger than the file
			shared   = "two-accounts" // a caller's id both used
			same     = "one-account"  // a caller's id one account used twice
			unnamed  = "00000000005"
			appended = "00000000006" // a file added to a task long after it was made
		)
		mustCreate(t, db,
			&model.Task{ID: 1, UserID: 10, WorkspaceID: 1, CreatedAt: at(0), Attachments: named(own, copied, shared, same)},
			&model.Task{ID: 2, UserID: 20, WorkspaceID: 2, CreatedAt: at(time.Minute), Attachments: named(copied, shared)},
			&model.Task{ID: 3, UserID: 10, WorkspaceID: 1, CreatedAt: at(-240 * time.Hour), Attachments: named(appended, same)},
			&model.Task{ID: 4, UserID: 20, WorkspaceID: 2, CreatedAt: at(2 * flatClockSlack), Attachments: named(late)},
			&model.Task{ID: 5, UserID: 20, WorkspaceID: 2, CreatedAt: at(0), Attachments: datatypes.JSON("null")},
			&model.Message{ID: 1, TaskID: 1, UserID: 10, CreatedAt: at(time.Second), Attachments: named(replied)},
			// Lists that are not one, and ids of no flat file, are passed over.
			&model.Task{ID: 7, UserID: 20, WorkspaceID: 2, CreatedAt: at(0), Attachments: datatypes.JSON(`{}`)},
			&model.Task{ID: 8, UserID: 20, WorkspaceID: 2, CreatedAt: at(0), Attachments: named("elsewhere")},
		)
		ids := []string{own, copied, replied, late, shared, same, unnamed, appended}
		var files []model.FlatFile
		for _, id := range ids {
			files = append(files, model.FlatFile{ID: id, Saved: saved})
		}
		if err := r.ClaimFlatAttachments(ctx, files); err != nil {
			t.Fatal(err)
		}
		want := []int64{10, 10, 10, 0, 0, 10, 0, 10}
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

// A deleted account's flat files are queued by their record, not by what its
// rows name, and are then nobody's.
func TestClearDeletedAccount_RemovesOnlyItsOwnFlatFiles(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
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
		"the records": func(db *gorm.DB) error { return db.Migrator().DropTable(&model.FlatAttachment{}) },
		"the tasks":   func(db *gorm.DB) error { return db.Migrator().DropTable(&model.Task{}) },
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
	broken := errors.New("broken")
	for _, op := range []string{"query", "update"} {
		db := openSharedDB(t, sqlite.Open("file:"+filepath.Join(t.TempDir(), "a.db")))
		migrateAll(t, db)
		mustCreate(t, db, &model.User{ID: 10, Email: "a"}, &model.FlatAttachment{ID: "mine", UserID: 10})
		r := New(&mockDB{db: db})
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
