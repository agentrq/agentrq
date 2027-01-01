// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/datatypes"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon/addontest"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/accounts"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

const (
	delUser  = int64(1000)
	delOther = int64(2000)
)

// notTheAccounts are the core tables a deleted account's rows stay in, or
// that hold none, with why. A new table fails the test below until it is
// here or DeleteAccount deletes from it.
var notTheAccounts = map[string]string{
	"ClosedAccountsMark":        "the server's: one mark, no account",
	"DeletedFile":               "the files still to remove, by storage key; each goes with its file",
	"FlatAttachment":            "whose an old attachment is: made nobody's, so no row claims the file again",
	"RevokedWorkspace":          "what refuses a deleted workspace's tokens; ids only",
	"SlackEventClaim":           "Slack's event ids, dropped by age",
	"OAuthCodeRedemption":       "a used code's hash, dropped by age",
	"AppConfiguration":          "the server's",
	"AppConfigurationHistory":   "the server's",
	"ServerRegion":              "the server's",
	"ServerMaintenance":         "the server's",
	"ServerMaintenanceInstance": "the server's: its instances, as maintenance begins",
	"AppAdmin":                  "the server's",
	"AppAdminOIDC":              "the server's",
	"MailFailure":               "the server's: how email last failed, with no address",
	"Mailing":                   "the server's: what an admin wrote to every account",
	"MailingPace":               "the server's: how fast they go out",
	"AccountDeletion":           "what refuses a deleted account's tokens; its id only",
	"RootAccount":               "when root was made; root is never deleted",
	"AccountIDReset":            "tokens of the old id are refused with the account by it",
	"MCPClient":                 "names every account shares",
	"Agent":                     "names every account shares",
	"AgentModel":                "names every account shares",
	"AgentEffort":               "names every account shares",
	"AgentMode":                 "names every account shares",
	"TelemetryAddOnAction":      "names every account shares",
	"TelemetryAggregation":      "the server's",
}

// seedAccount gives the account id one row in every table, each naming the
// others by that same id: its workspace, task, skill, doc and hook.
func seedAccount(t *testing.T, db *gorm.DB, id int64, tag string) {
	t.Helper()
	for _, m := range model.Migrated() {
		v := reflect.New(reflect.TypeOf(m).Elem())
		for _, f := range reflect.VisibleFields(v.Elem().Type()) {
			field := v.Elem().FieldByIndex(f.Index)
			switch {
			case f.Name == "ForkOfID", f.Name == "ParentID":
			case field.Kind() == reflect.Int64 && (f.Name == "ID" || strings.HasSuffix(f.Name, "ID")):
				field.SetInt(id)
			case field.Kind() == reflect.Uint8 && strings.HasSuffix(f.Name, "ID"):
				field.SetUint(uint64(id / 1000))
			case field.Kind() == reflect.String && !strings.Contains(f.Tag.Get("gorm"), "default"):
				field.SetString(tag)
			case f.Type.Kind() == reflect.Slice && f.Type.ConvertibleTo(reflect.TypeOf(json.RawMessage{})):
				field.SetBytes([]byte("[]"))
			case f.Type == reflect.TypeOf(time.Time{}):
				field.Set(reflect.ValueOf(dbT0))
			}
		}
		mustCreate(t, db, v.Interface())
	}
	mustCreate(t, db, &model.User{ID: id, Email: tag, Name: tag})
}

// tablesCleared splits the core tables by whether one of the two seeded rows
// is gone.
func tablesCleared(t *testing.T, db *gorm.DB) (cleared, kept []string) {
	t.Helper()
	for _, m := range model.Migrated() {
		var n int64
		name := reflect.TypeOf(m).Elem().Name()
		if err := db.Unscoped().Model(m).Count(&n).Error; err != nil {
			t.Fatal(err)
		}
		if n == 2 || name == "DeletedFile" {
			kept = append(kept, name)
		} else if n == 1 {
			cleared = append(cleared, name)
		} else {
			t.Errorf("%s holds %d rows, want 1 or 2", name, n)
		}
	}
	return cleared, kept
}

// filesLeft are the files still to remove, as "store key", in order.
func filesLeft(t *testing.T, r Repository) []string {
	t.Helper()
	var got []string
	for _, store := range model.FileStores {
		files, err := r.ListDeletedFiles(context.Background(), store, "", 100)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			got = append(got, f.Store+" "+f.StorageKey)
		}
	}
	slices.Sort(got)
	return got
}

// deleteWhole deletes the account as the server does: marked, then cleared.
func deleteWhole(r Repository, id int64, at time.Time) (model.DeletedAccount, error) {
	if err := r.DeleteAccount(context.Background(), id, at); err != nil {
		return model.DeletedAccount{}, err
	}
	return r.ClearDeletedAccount(context.Background(), id, at)
}

func userRow(t *testing.T, db *gorm.DB, id int64) (model.User, bool) {
	t.Helper()
	a, err := keptAccounts.Get(db, id)
	if errors.Is(err, ErrNotFound) {
		a, err = keptAccounts.Deleted(db, id)
	}
	if err != nil && !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	return accounts.ToModel(a), err == nil
}

func migrateAll(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := db.AutoMigrate(model.Migrated()...); err != nil {
		t.Fatal(err)
	}
}

func TestDeleteAccount_DeletesFromEveryTableButItsOwnRow(t *testing.T) {
	forEachKept(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		seedAccount(t, db, delUser, "a")
		seedAccount(t, db, delOther, "b")
		if err := db.Model(&model.Session{}).Where("1 = 1").Update("status", "running").Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Where("1 = 1").Delete(&model.DeletedFile{}).Error; err != nil {
			t.Fatal(err)
		}
		at := dbT0.Add(time.Hour)
		if err := r.DeleteAccount(context.Background(), delUser, at); err != nil {
			t.Fatal(err)
		}
		// Nothing but its row changes while its owner waits.
		if cleared, _ := tablesCleared(t, db); len(cleared) != 0 {
			t.Errorf("marking the account deleted cleared %v", cleared)
		}
		gone, err := r.ClearDeletedAccount(context.Background(), delUser, at)
		if err != nil {
			t.Fatal(err)
		}
		if got := filesLeft(t, r); !slices.Equal(got, []string{"attachments a", "hooks a", "pano a", "skills a"}) {
			t.Errorf("files to remove: %v", got)
		}
		var rows int64
		if err := db.Table(addontest.AccountsTable).Count(&rows).Error; err != nil || rows != 2 {
			t.Errorf("%d rows of accounts, %v, want both kept", rows, err)
		}
		_, kept := tablesCleared(t, db)
		for _, name := range kept {
			if notTheAccounts[name] == "" {
				t.Errorf("%s keeps the account's row: delete it in ClearDeletedAccount, or say in notTheAccounts why it stays", name)
			}
		}
		for name := range notTheAccounts {
			if !slices.Contains(kept, name) {
				t.Errorf("%s was cleared, though it is in notTheAccounts", name)
			}
		}

		u, _ := userRow(t, db, delUser)
		if u.Email != model.DeletedEmail(delUser) {
			t.Errorf("email %q", u.Email)
		}
		if u.Name != "" || u.Picture != "" || !u.DeletedAt.Valid || !u.DeletedAt.Time.Equal(at) {
			t.Errorf("the row kept: %+v", u)
		}
		if other, _ := userRow(t, db, delOther); other.Email != "b" || other.Name != "b" || other.DeletedAt.Valid {
			t.Errorf("another account changed: %+v", other)
		}
		if !slices.Equal(gone.MachineIDs, []int64{delUser}) || !slices.Equal(gone.Sessions, []model.MachineSession{{MachineID: delUser, ID: delUser}}) ||
			gone.GitLab == nil || gone.GitLab.UserID != delUser {
			t.Errorf("left to undo: %+v", gone)
		}

		// It is gone for every read, and the address is free again.
		if _, err := r.SystemGetUser(context.Background(), delUser); !errors.Is(err, ErrNotFound) {
			t.Errorf("a deleted account is still found: %v", err)
		}
		if err := r.DeleteAccount(context.Background(), delUser, at.Add(time.Hour)); !errors.Is(err, ErrNotFound) {
			t.Errorf("deleted twice: %v", err)
		}
		if again, _ := userRow(t, db, delUser); again.Email != u.Email || !again.DeletedAt.Time.Equal(at) {
			t.Errorf("a second deletion changed the row: %+v", again)
		}
		if _, err := r.CreateUser(context.Background(), model.User{ID: 3000, Email: "a"}); err != nil {
			t.Errorf("signing up again with the address: %v", err)
		}
	})
}

// A fork goes before its parent, its files listed under the parent's id, and
// a task whose workspace is already gone goes with its rows.
func TestDeleteAccount_ForksFilesAndTasksWithNoWorkspace(t *testing.T) {
	withKept(t, testDeleteAccount_ForksFilesAndTasksWithNoWorkspace)
}

func testDeleteAccount_ForksFilesAndTasksWithNoWorkspace(t *testing.T, in func(*gorm.DB, Repository) Repository) {
	rec := &hookRec{}
	db, r := hooked(t, rec)
	r = in(db, r)
	file := datatypes.JSON(`[{"id":"f1","filename":"a.png"}]`)
	// Moved here from 100, where its file stayed.
	moved := datatypes.JSON(`[{"id":"f2","url":"https://x/storage/artifacts/` + storage.AttachmentKey(100, 2, "f2") + `"},{"id":"../up"}]`)
	mustCreate(t, db, &model.User{ID: 10, Email: "ada@example.com", Picture: "https://cdn/avatars/u-1/0123456789abcdef.png"},
		&model.Workspace{ID: 102, UserID: 10, Name: "fork", ForkOfID: 100},
		&model.Task{ID: 1, UserID: 10, WorkspaceID: 102, Attachments: file},
		&model.Task{ID: 2, UserID: 10, WorkspaceID: 101},
		&model.Message{ID: 5, TaskID: 2, UserID: 10, Attachments: moved},
		&model.Task{ID: 3, UserID: 10, WorkspaceID: 999, Attachments: file},
		// The parent was 98, then 99: a reset may have left a file under either.
		&model.WorkspaceIDReset{OldID: 98, NewID: 99, UserID: 10, ResetAt: dbT0},
		&model.WorkspaceIDReset{OldID: 99, NewID: 100, UserID: 10, ResetAt: dbT0},
		&model.Message{ID: 6, TaskID: 3, UserID: 10},
		&model.PanoDoc{ID: 8, UserID: 10})
	at := dbT0
	if _, err := deleteWhole(r, 10, at); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"attachments " + storage.AttachmentKey(98, 1, "f1"),
		"attachments " + storage.AttachmentKey(98, 2, "f2"),
		"attachments " + storage.AttachmentKey(98, 3, "f1"),
		"attachments " + storage.AttachmentKey(99, 1, "f1"),
		"attachments " + storage.AttachmentKey(99, 2, "f2"),
		"attachments " + storage.AttachmentKey(99, 3, "f1"),
		"attachments " + storage.AttachmentKey(100, 1, "f1"), // the fork's, under its parent
		"attachments " + storage.AttachmentKey(100, 2, "f2"), // where the move left it
		"attachments " + storage.AttachmentKey(101, 2, "f2"),
		"attachments " + storage.AttachmentKey(999, 3, "f1"), // its workspace is gone
		"avatars " + storage.AvatarPrefix(10) + "0123456789abcdef.png",
	}
	if got := filesLeft(t, r); !slices.Equal(got, want) {
		t.Errorf("files to remove\n%v, want\n%v", got, want)
	}
	if n := countRows(db, &model.Task{}, "1 = 1") + countRows(db, &model.Message{}, "1 = 1"); n != 0 {
		t.Errorf("%d tasks and messages left", n)
	}
	got := rec.took()
	for _, want := range []string{"WorkspaceDeleted 102", "WorkspaceDeleted 100", "WorkspaceDeleted 101", "PanoDocDeleted 8", "AccountDeleted 10", "after AccountDeleted"} {
		if !strings.Contains(got, want) {
			t.Errorf("hooks ran %q, without %q", got, want)
		}
	}
	if strings.Index(got, "WorkspaceDeleted 102") > strings.Index(got, "WorkspaceDeleted 100") {
		t.Errorf("the parent went before its fork: %q", got)
	}
	if strings.Index(got, "AccountDeleted 10") < strings.Index(got, "PanoDocDeleted 8") {
		t.Errorf("AccountDeleted ran before the account's rows were gone: %q", got)
	}
}

func TestClearDeletedAccount_AHookThatRefusesUndoesIt(t *testing.T) {
	withKept(t, testClearDeletedAccount_AHookThatRefusesUndoesIt)
}

func testClearDeletedAccount_AHookThatRefusesUndoesIt(t *testing.T, in func(*gorm.DB, Repository) Repository) {
	rec := &hookRec{}
	db, r := hooked(t, rec)
	r = in(db, r)
	mustCreate(t, db, &model.User{ID: 10, Email: "ada@example.com"}, &model.PanoDoc{ID: 8, UserID: 10})
	rec.fail = "AccountDeleting"
	if err := r.DeleteAccount(context.Background(), 10, dbT0); !errors.Is(err, errHook) {
		t.Errorf("AccountDeleting: %v", err)
	}
	if u, _ := userRow(t, db, 10); u.Email != "ada@example.com" || u.DeletedAt.Valid {
		t.Errorf("a refused deletion changed the row: %+v", u)
	}
	rec.fail = ""
	rec.took()
	if err := r.DeleteAccount(context.Background(), 10, dbT0); err != nil {
		t.Fatal(err)
	}
	// An add-on hears of the address while it is still there.
	if got := rec.took(); !strings.Contains(got, "AccountDeleting 10 ada@example.com") || strings.Contains(got, "AccountDeleted") {
		t.Errorf("hooks ran %q", got)
	}
	for _, fail := range []string{"PanoDocDeleted", "AccountDeleted", "WorkspaceDeleted"} {
		rec.fail = fail
		if _, err := r.ClearDeletedAccount(context.Background(), 10, dbT0); !errors.Is(err, errHook) {
			t.Errorf("%s: %v", fail, err)
		}
		if countRows(db, &model.Workspace{}, "1 = 1") != 2 || countRows(db, &model.PanoDoc{}, "1 = 1") != 1 {
			t.Errorf("%s: half deleted", fail)
		}
	}
}

// Whichever statement fails, nothing is done and the error comes back.
func TestDeleteAccount_IsAllOrNothing(t *testing.T) { withKept(t, testDeleteAccount_IsAllOrNothing) }

func testDeleteAccount_IsAllOrNothing(t *testing.T, in func(*gorm.DB, Repository) Repository) {
	db, r := crudDB(t)
	r = in(db, r)
	migrateAll(t, db)
	seedAccount(t, db, delUser, "a")
	if _, err := r.UpdateUser(context.Background(), model.User{ID: delUser, Email: "a", Name: "a", Picture: "https://cdn/0123456789abcdef.png"}); err != nil {
		t.Fatal(err)
	}
	untilItWorks := func(name string, run func() error, untouched func() bool) {
		t.Helper()
		for n := 1; ; n++ {
			if n > 200 {
				t.Fatalf("%s never succeeded", name)
			}
			ran := failNth(db, n)
			err := run()
			reached := *ran >= n
			failNth(db, 0)
			if !reached {
				if err != nil {
					t.Fatalf("%s with no failure: %v", name, err)
				}
				return
			}
			if err == nil || !untouched() {
				t.Fatalf("statement %d of %s failed: %v, untouched %v", n, name, err, untouched())
			}
		}
	}
	untilItWorks("DeleteAccount", func() error { return r.DeleteAccount(context.Background(), delUser, dbT0) }, func() bool {
		u, _ := userRow(t, db, delUser)
		return !u.DeletedAt.Valid && u.Email == "a" && countRows(db, &model.DeletedFile{}, "1 = 1") == 1
	})
	untilItWorks("ClearDeletedAccount", func() error {
		_, err := r.ClearDeletedAccount(context.Background(), delUser, dbT0)
		return err
	}, func() bool {
		return countRows(db, &model.Task{}, "1 = 1") == 1 && countRows(db, &model.DeletedFile{}, "1 = 1") == 2
	})
}

// What a request under way wrote after the deletion goes too; an account
// that is not deleted is never touched.
func TestClearDeletedAccount(t *testing.T) {
	forEachKept(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		ctx := context.Background()
		seedAccount(t, db, delUser, "a")
		if _, err := r.ClearDeletedAccount(ctx, delUser, dbT0); !errors.Is(err, ErrNotFound) {
			t.Fatalf("cleared an account that is not deleted: %v", err)
		}
		if deleted, err := r.AccountDeleted(ctx, delUser); deleted || err != nil {
			t.Errorf("an account that is there: deleted %v, %v", deleted, err)
		}
		if countRows(db, &model.Workspace{}, "1 = 1") != 1 {
			t.Fatal("an account that is not deleted lost its workspace")
		}
		if _, err := deleteWhole(r, delUser, dbT0); err != nil {
			t.Fatal(err)
		}
		if deleted, err := r.AccountDeleted(ctx, delUser); !deleted || err != nil {
			t.Errorf("a deleted account: deleted %v, %v", deleted, err)
		}
		mustCreate(t, db, &model.Telemetry{UserID: delUser, WorkspaceID: 1}, &model.Workspace{ID: 1001, UserID: delUser, Name: "late"},
			&model.AccountImportJob{ID: 1, UserID: delUser, ByUserID: 3, Kind: "team", ThingID: 9, FileSum: "sum", Status: model.AccountImportQueued, Result: "r"},
			&model.AccountImportJob{ID: 2, UserID: delUser, Kind: "account", Status: model.AccountImportDone},
			&model.AccountImportJob{ID: 3, UserID: delUser + 1, Kind: "account", Status: model.AccountImportQueued})
		gone, err := r.ClearDeletedAccount(ctx, delUser, dbT0)
		if err != nil {
			t.Fatal(err)
		}
		if len(gone.Imports) != 1 || !reflect.DeepEqual(gone.Imports[0], model.AccountImportJob{ID: 1, UserID: delUser, ByUserID: 3, Kind: "team", ThingID: 9, FileSum: "sum"}) {
			t.Errorf("imports that had not ended: %+v", gone.Imports)
		}
		if n := countRows(db, &model.Telemetry{}, "1 = 1") + countRows(db, &model.Workspace{}, "1 = 1"); n != 0 {
			t.Errorf("%d late rows left", n)
		}
		if u, ok := userRow(t, db, delUser); !ok || u.Email != model.DeletedEmail(delUser) {
			t.Errorf("the row kept: %+v", u)
		}
		if _, err := r.ClearDeletedAccount(ctx, delUser, dbT0); err != nil {
			t.Errorf("clearing twice: %v", err)
		}
	})
	db, r := crudDB(t)
	failAll(t, db)
	_, err := r.ClearDeletedAccount(context.Background(), delUser, dbT0)
	wantInjected(t, "ClearDeletedAccount", err)
	deleted, err := r.AccountDeleted(context.Background(), delUser)
	wantInjected(t, "AccountDeleted", err)
	if deleted {
		t.Error("an account that cannot be read is not called deleted")
	}
}

// The accounts deleted lately go by deleted_at alone: one never deleted, whose
// deleted_at is null, is never among them.
func TestListAccountsDeletedSince(t *testing.T) {
	forEachKept(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		deleted := func(at time.Time) gorm.DeletedAt { return gorm.DeletedAt{Time: at, Valid: true} }
		mustCreate(t, db,
			&model.User{ID: 5, Email: "active"},
			&model.User{ID: 2, Email: "old", DeletedAt: deleted(dbT0.Add(-time.Second))},
			&model.User{ID: 3, Email: "edge", DeletedAt: deleted(dbT0)},
			&model.User{ID: 4, Email: "young", DeletedAt: deleted(dbT0.Add(time.Second))})
		if ids, err := r.ListAccountsDeletedSince(context.Background(), dbT0); err != nil || !slices.Equal(ids, []int64{3, 4}) {
			t.Errorf("deleted lately: %v, %v", ids, err)
		}
	})
}

// A sign-in under way while the account is deleted must not bring it back.
func TestUpdateUser_NeverBringsADeletedAccountBack(t *testing.T) {
	forEachKept(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		ctx := context.Background()
		u, err := r.CreateUser(ctx, model.User{ID: 7, Email: "ada@example.com", Name: "Ada"})
		if err != nil {
			t.Fatal(err)
		}
		if err := r.DeleteAccount(ctx, 7, dbT0); err != nil {
			t.Fatal(err)
		}
		if _, err := r.UpdateUser(ctx, u); !errors.Is(err, ErrNotFound) {
			t.Errorf("UpdateUser on a deleted account = %v, want ErrNotFound", err)
		}
		if got, _ := userRow(t, db, 7); got.Email != model.DeletedEmail(7) || got.Name != "" || !got.DeletedAt.Valid {
			t.Errorf("the row after: %+v", got)
		}
	})
}

// Files are listed a store and a page at a time past the last, and forgotten
// one by one.
func TestDeletedFiles(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		ctx := context.Background()
		for _, f := range []model.DeletedFile{{Store: "pano", StorageKey: "1"}, {Store: "skills", StorageKey: "3"}, {Store: "skills", StorageKey: "2"}, {Store: "skills", StorageKey: "1"}} {
			f.CreatedAt = dbT0
			mustCreate(t, db, &f)
		}
		page, err := r.ListDeletedFiles(ctx, "skills", "", 2)
		if err != nil || len(page) != 2 || page[1].StorageKey != "2" {
			t.Fatalf("first page %+v, %v", page, err)
		}
		next, err := r.ListDeletedFiles(ctx, "skills", "2", 2)
		if err != nil || len(next) != 1 || next[0].StorageKey != "3" {
			t.Errorf("next page %+v, %v", next, err)
		}
		if err := r.ForgetDeletedFile(ctx, page[0]); err != nil {
			t.Fatal(err)
		}
		if got := filesLeft(t, r); !slices.Equal(got, []string{"pano 1", "skills 2", "skills 3"}) {
			t.Errorf("left %v", got)
		}
	})
}

// An account whose data was never deleted is listed however long ago it was,
// until it is; one deleted lately is, either way; and one not deleted never.
func TestListAccountsToClear(t *testing.T) {
	forEachKept(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		ctx := context.Background()
		mustCreate(t, db, &model.User{ID: 5, Email: "active"}, &model.User{ID: 2, Email: "old"}, &model.User{ID: 3, Email: "lately"})
		if err := r.DeleteAccount(ctx, 2, dbT0.AddDate(-1, 0, 0)); err != nil {
			t.Fatal(err)
		}
		if _, err := deleteWhole(r, 3, dbT0); err != nil {
			t.Fatal(err)
		}
		if ids, err := r.ListAccountsToClear(ctx, dbT0, dbT0.AddDate(0, 0, -30)); err != nil || !slices.Equal(ids, []int64{2, 3}) {
			t.Errorf("to clear: %v, %v; want the one never cleared too", ids, err)
		}
		if _, err := r.ClearDeletedAccount(ctx, 2, dbT0); err != nil {
			t.Fatal(err)
		}
		if ids, err := r.ListAccountsToClear(ctx, dbT0, dbT0.AddDate(0, 0, -30)); err != nil || !slices.Equal(ids, []int64{3}) {
			t.Errorf("to clear after it was: %v, %v", ids, err)
		}
	})
}

// One cleared long ago is cleared again, for an add-on that holds rows since;
// and one whose row still names its address, from a build that kept it, loses
// it.
func TestListAccountsToClear_ComesBackToTheOldOnes(t *testing.T) {
	forEachKept(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		ctx := context.Background()
		month, long := dbT0.AddDate(0, 0, -30), gorm.DeletedAt{Time: dbT0.AddDate(-1, 0, 0), Valid: true}
		recent := dbT0.AddDate(0, 0, -29)
		mustCreate(t, db,
			&model.User{ID: 5, Email: "active", ClearedAt: &month},
			&model.User{ID: 2, Email: model.DeletedEmail(2), DeletedAt: long, ClearedAt: &month},
			&model.User{ID: 3, Email: model.DeletedEmail(3), DeletedAt: long, ClearedAt: &recent},
			&model.User{ID: 4, Email: "deleted_4_ada@example.com", DeletedAt: long, ClearedAt: &recent})
		if ids, err := r.ListAccountsToClear(ctx, dbT0, month); err != nil || !slices.Equal(ids, []int64{2, 4}) {
			t.Errorf("to clear: %v, %v; want the one cleared a month ago and the one with an address", ids, err)
		}
		for _, id := range []int64{2, 4} {
			if _, err := r.ClearDeletedAccount(ctx, id, dbT0); err != nil {
				t.Fatal(err)
			}
			if u, _ := userRow(t, db, id); u.Email != model.DeletedEmail(id) {
				t.Errorf("the row still says %q", u.Email)
			}
		}
		if ids, err := r.ListAccountsToClear(ctx, dbT0, month); err != nil || len(ids) != 0 {
			t.Errorf("to clear after they were: %v, %v", ids, err)
		}
	})
}

// A task written while its account is cleared, after the files were listed,
// must not go without its file: it stays for the next clear, or its file is
// listed with it.
func TestClearDeletedAccount_KeepsTheFileOfALateTask(t *testing.T) {
	forEachKept(t, func(t *testing.T, db *gorm.DB, r Repository) {
		if db.Name() != "postgres" {
			t.Skip("SQLite has one writer")
		}
		migrateAll(t, db)
		ctx := context.Background()
		mustCreate(t, db, &model.User{ID: 10, Email: "a"}, &model.Workspace{ID: 100, UserID: 10})
		if err := r.DeleteAccount(ctx, 10, dbT0); err != nil {
			t.Fatal(err)
		}
		late := false
		if err := db.Callback().Delete().Before("gorm:delete").Register("test:late", func(tx *gorm.DB) {
			if late {
				return
			}
			late = true
			if err := db.Session(&gorm.Session{NewDB: true}).Create(&model.Task{ID: 7, UserID: 10, WorkspaceID: 100, Attachments: datatypes.JSON(`[{"id":"f1"}]`)}).Error; err != nil {
				t.Error(err)
			}
		}); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if _, err := r.ClearDeletedAccount(ctx, 10, dbT0); err != nil {
				t.Fatal(err)
			}
		}
		if got := filesLeft(t, r); !late || !slices.Equal(got, []string{"attachments " + storage.AttachmentKey(100, 7, "f1")}) {
			t.Errorf("files to remove %v, want the late task's", got)
		}
		if n := countRows(db, &model.Task{}, "1 = 1"); n != 0 {
			t.Errorf("%d tasks left", n)
		}
	})
}

func TestWrittenMeanwhile(t *testing.T) {
	for want, errs := range map[bool][]error{
		true:  {gorm.ErrForeignKeyViolated, &pgconn.PgError{Code: "40001"}, fmt.Errorf("commit: %w", &pgconn.PgError{Code: "40P01"})},
		false: {nil, errInjected, &pgconn.PgError{Code: "23505"}},
	} {
		for _, err := range errs {
			if got := writtenMeanwhile(err); got != want {
				t.Errorf("writtenMeanwhile(%v) = %v", err, got)
			}
		}
	}
}

// An agent at work when its account is deleted cannot make the deletion
// fail: a write refused by a foreign key is tried again, not forever.
func TestClearDeletedAccount_TriesAgainBehindAWorkingAgent(t *testing.T) {
	withKept(t, testClearDeletedAccount_TriesAgainBehindAWorkingAgent)
}

func testClearDeletedAccount_TriesAgainBehindAWorkingAgent(t *testing.T, in func(*gorm.DB, Repository) Repository) {
	for refusals, want := range map[int]error{clearAttempts - 1: nil, clearAttempts: gorm.ErrForeignKeyViolated} {
		db, r := crudDB(t)
		r = in(db, r)
		migrateAll(t, db)
		seedAccount(t, db, delUser, "a")
		left := refusals
		if err := db.Callback().Delete().Before("gorm:delete").Register("test:fk", func(tx *gorm.DB) {
			if tx.Statement.Table == "tasks" && left > 0 {
				left--
				_ = tx.AddError(gorm.ErrForeignKeyViolated)
			}
		}); err != nil {
			t.Fatal(err)
		}
		_, err := deleteWhole(r, delUser, dbT0)
		if !errors.Is(err, want) || left != 0 {
			t.Errorf("refused %d times: %v with %d refusals left, want %v", refusals, err, left, want)
		}
		if n := countRows(db, &model.Task{}, "1 = 1"); (n == 0) != (want == nil) {
			t.Errorf("refused %d times: %d tasks left", refusals, n)
		}
	}
}

// The same with a real agent: messages keep landing on the account's tasks
// while it is deleted, from another connection.
func TestClearDeletedAccount_WhileAnAgentWrites(t *testing.T) {
	forEachKept(t, func(t *testing.T, db *gorm.DB, r Repository) {
		if db.Name() != "postgres" {
			t.Skip("SQLite has one writer")
		}
		migrateAll(t, db)
		mustCreate(t, db, &model.User{ID: 10, Email: "a"}, &model.Workspace{ID: 100, UserID: 10})
		for id := int64(1); id <= 50; id++ {
			mustCreate(t, db, &model.Task{ID: id, UserID: 10, WorkspaceID: 100})
		}
		stop, done := make(chan struct{}), make(chan struct{})
		started := make(chan struct{})
		go func() {
			defer close(done)
			for id := int64(1000); ; id++ {
				select {
				case <-stop:
					return
				default:
				}
				_ = db.Create(&model.Message{ID: id, TaskID: id%50 + 1, UserID: 10}).Error
				time.Sleep(10 * time.Millisecond)
				if id == 1005 {
					close(started)
				}
			}
		}()
		<-started
		_, err := deleteWhole(r, 10, dbT0)
		close(stop)
		<-done
		if err != nil {
			t.Errorf("deleting while an agent writes: %v", err)
		}
		if n := countRows(db, &model.Message{}, "1 = 1"); n != 0 {
			t.Errorf("%d messages left", n)
		}
	})
}
