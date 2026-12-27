// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addon/addontest"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
	"github.com/agentrq/agentrq/backend/internal/repository/accounts"
)

// withKept runs fn with an add-on keeping the accounts. fn passes the database
// it made, and its repository, to in, and goes on with the repository in
// answers.
func withKept(t *testing.T, fn func(t *testing.T, in func(*gorm.DB, Repository) Repository)) {
	t.Helper()
	fn(t, func(db *gorm.DB, _ Repository) Repository { return keptByAddOn(t, db) })
}

// forEachKept is forEachDB with an add-on keeping the accounts.
func forEachKept(t *testing.T, fn func(t *testing.T, db *gorm.DB, r Repository)) {
	t.Helper()
	forEachDB(t, func(t *testing.T, db *gorm.DB, _ Repository) { fn(t, db, keptByAddOn(t, db)) })
}

// keptByAddOn is db's repository with an add-on keeping the accounts.
func keptByAddOn(t *testing.T, db *gorm.DB) Repository {
	t.Helper()
	if err := errors.Join(addontest.Accounts{}.Migrate(db), db.AutoMigrate(&model.ServerRegion{}, &model.AccountDeletion{}, &model.RootAccount{})); err != nil {
		t.Fatal(err)
	}
	return NewWithAccounts(&mockDB{db: db}, func() addon.Accounts { return keptAccounts })
}

// keptAccounts is the store of keptByAddOn.
var keptAccounts = accounts.WithRoot(addontest.Accounts{})

// Making an account runs AccountCreated in its transaction, whichever store
// keeps it.
func TestAccountCreatedHook(t *testing.T) {
	withKept(t, func(t *testing.T, in func(*gorm.DB, Repository) Repository) {
		rec := &hookRec{}
		db, r := hooked(t, rec)
		r = in(db, r)
		ctx := context.Background()
		rec.fail = "AccountCreated"
		if _, err := r.CreateUser(ctx, model.User{ID: 7, Email: "ada@example.com"}); !errors.Is(err, errHook) {
			t.Errorf("a refused account: %v", err)
		}
		if _, err := r.SystemGetUser(ctx, 7); !errors.Is(err, ErrNotFound) {
			t.Errorf("a refused account is there: %v", err)
		}
		rec.fail = ""
		rec.took()
		if _, err := r.CreateUser(ctx, model.User{ID: 7, Email: "ada@example.com"}); err != nil {
			t.Fatal(err)
		}
		if got := rec.took(); got != "AccountCreated 7 ada@example.com; after AccountCreated" {
			t.Errorf("creating ran %q", got)
		}
		if _, err := r.CreateUser(ctx, model.User{ID: 7, Email: "other@example.com"}); err == nil || rec.took() != "" {
			t.Errorf("an account that was not made ran a hook: %v", err)
		}
	})
}

// Every write that makes a top-level object runs ObjectCreated once, in its
// transaction, and a refusal undoes it. A write of one there already runs none.
func TestObjectCreatedHook(t *testing.T) {
	rec := &hookRec{}
	db, r := hooked(t, rec)
	ctx := context.Background()
	skill := model.Skill{ID: 20, UserID: 10, Name: "ship", Description: "d"}
	added := model.Skill{ID: 21, UserID: 10, Name: "added", Description: "d"}
	doc := model.PanoDoc{ID: 30, UserID: 10, Title: "Plan", Version: 1, UpdatedAt: dbT0, ExpiresAt: dbT0.Add(time.Hour)}
	file := []model.SkillFile{{ID: 40, Path: "SKILL.md", SHA256: "1"}}
	seen := map[addon.ObjectType]bool{}
	for _, tc := range []struct {
		name string
		make func() error
		row  any
		id   int64
		want addon.ObjectType
	}{
		{"workspace", func() error {
			_, err := r.CreateWorkspace(ctx, model.Workspace{ID: 110, UserID: 10, Name: "new"})
			return err
		}, &model.Workspace{}, 110, addon.ObjectWorkspace},
		{"fork", func() error {
			_, err := r.CreateWorkspace(ctx, model.Workspace{ID: 111, UserID: 10, Name: "fork", ForkOfID: 100, ClearContextDefault: true})
			return err
		}, &model.Workspace{}, 111, addon.ObjectWorkspace},
		{"machine", func() error {
			_, err := r.CreateMachine(ctx, model.Machine{ID: 12, UserID: 10, Name: "pi"})
			return err
		}, &model.Machine{}, 12, addon.ObjectMachine},
		{"event", func() error {
			_, err := r.CreateEvent(ctx, model.Event{ID: 13, UserID: 10, Name: "e"})
			return err
		}, &model.Event{}, 13, addon.ObjectEvent},
		{"workflow", func() error {
			_, err := r.CreateWorkflow(ctx, model.Workflow{ID: 14, UserID: 10, Name: "w"})
			return err
		}, &model.Workflow{}, 14, addon.ObjectWorkflow},
		{"hook", func() error {
			_, err := r.CreateHook(ctx, model.Hook{ID: 15, UserID: 10, Name: "h"})
			return err
		}, &model.Hook{}, 15, addon.ObjectHook},
		{"hook registration", func() error { return r.CreateHookRegistration(ctx, model.HookRegistration{ID: 16, UserID: 10}) }, &model.HookRegistration{}, 16, addon.ObjectHookRegistration},
		{"skill", func() error { _, _, err := r.ReplaceSkill(ctx, skill, true, file, nil); return err }, &model.Skill{}, 20, addon.ObjectSkill},
		{"skill by a file", func() error {
			_, _, _, err := r.UpsertSkillFile(ctx, added, true, model.SkillFile{ID: 41, Path: "SKILL.md", SHA256: "1"}, nil, nil)
			return err
		}, &model.Skill{}, 21, addon.ObjectSkill},
		{"skills copied", func() error {
			return r.(*repository).change(ctx, func(tx *gorm.DB) error {
				return CreateAccountSkills(tx, []model.Skill{{ID: 22, UserID: 10, Name: "copied"}}, nil)
			})
		}, &model.Skill{}, 22, addon.ObjectSkill},
		{"pano doc", func() error { return r.SavePanoDoc(ctx, doc, true, nil, nil, nil) }, &model.PanoDoc{}, 30, addon.ObjectPano},
	} {
		there := func() int64 { return countRows(db, tc.row, "id = ?", tc.id) }
		rec.fail = "ObjectCreated"
		if err := tc.make(); !errors.Is(err, errHook) || there() != 0 {
			t.Errorf("%s refused: %v, %d rows", tc.name, err, there())
		}
		rec.fail = ""
		rec.took()
		if err := tc.make(); err != nil || there() != 1 {
			t.Fatalf("%s: %v, %d rows", tc.name, err, there())
		}
		if got, want := rec.took(), "ObjectCreated "+string(tc.want)+" "+fmt.Sprint(tc.id)+" 10"; !strings.HasPrefix(got, want) || strings.Count(got, "ObjectCreated") != 2 {
			t.Errorf("%s ran %q, want %q once", tc.name, got, want)
		}
		seen[tc.want] = true
	}
	for _, typ := range addon.ObjectTypes() {
		if !seen[typ] {
			t.Errorf("no write here makes a %s", typ)
		}
	}

	for name, again := range map[string]func() error{
		"skill": func() error { _, _, err := r.ReplaceSkill(ctx, skill, false, file, nil); return err },
		"skill by a file": func() error {
			_, _, _, err := r.UpsertSkillFile(ctx, added, false, model.SkillFile{ID: 42, Path: "a.md", SHA256: "2"}, nil, nil)
			return err
		},
		"hook":          func() error { _, err := r.CreateHook(ctx, model.Hook{ID: 15, UserID: 10, Name: "h"}); return err },
		"built-in hook": func() error { _, err := r.CreateHook(ctx, model.Hook{ID: 17, Name: "github"}); return err },
		"pano doc":      func() error { return r.SavePanoDoc(ctx, doc, false, nil, nil, nil) },
	} {
		if err := again(); err != nil {
			t.Errorf("%s again: %v", name, err)
		}
		if got := rec.took(); strings.Contains(got, "ObjectCreated") {
			t.Errorf("%s again ran %q", name, got)
		}
	}
}

// An agent's session runs AgentStarting in its transaction, and a refusal
// leaves no session. One started again, and a sign-in, run none.
func TestAgentStartingHook(t *testing.T) {
	rec := &hookRec{fail: "AgentStarting"}
	db, r := hooked(t, rec)
	ctx := context.Background()
	s := model.Session{ID: 50, UserID: 10, WorkspaceID: 100, MachineID: 12, Kind: "claude-code", Status: "starting"}
	there := func(id int64) int64 { return countRows(db, &model.Session{}, "id = ?", id) }

	if _, err := r.CreateSession(ctx, s, false); !errors.Is(err, errHook) || there(50) != 0 {
		t.Errorf("refused: %v, %d rows", err, there(50))
	}
	if got := rec.took(); got != "AgentStarting 50 10 100 12" {
		t.Errorf("refused, it ran %q", got)
	}
	// The hook still refuses: neither of these asks it.
	again, login := s, s
	again.ID, login.ID, login.Kind = 51, 52, model.SessionKindACPLogin
	if _, err := r.CreateSession(ctx, again, true); err != nil || there(51) != 1 {
		t.Errorf("started again: %v, %d rows", err, there(51))
	}
	if _, err := r.CreateSession(ctx, login, false); err != nil || there(52) != 1 {
		t.Errorf("sign-in: %v, %d rows", err, there(52))
	}
	if got := rec.took(); got != "" {
		t.Errorf("an agent started again or a sign-in ran %q", got)
	}
	rec.fail = ""
	if got, err := r.CreateSession(ctx, s, false); err != nil || got.ID != 50 || there(50) != 1 {
		t.Errorf("let start: %v, %d rows", err, there(50))
	}
	if got := rec.took(); got != "AgentStarting 50 10 100 12; after AgentStarting" {
		t.Errorf("let start, it ran %q", got)
	}
}

// Whether a running agent could start again is asked of the hooks as its start
// would be, and leaves the row, and what they queue, as if it never was.
func TestTryStartAgain(t *testing.T) {
	rec := &hookRec{}
	db, r := hooked(t, rec)
	ctx := context.Background()
	for _, s := range []model.Session{
		{ID: 50, UserID: 10, WorkspaceID: 100, MachineID: 12, Kind: "claude-code", Status: "running"},
		{ID: 51, UserID: 10, WorkspaceID: 101, MachineID: 12, Kind: model.SessionKindACPLogin, Status: "running"},
	} {
		if err := db.Create(&s).Error; err != nil {
			t.Fatal(err)
		}
	}
	status := func(id int64) (s string) {
		db.Model(&model.Session{}).Where("id = ?", id).Pluck("status", &s)
		return s
	}
	if err := r.TryStartAgain(ctx, 50, 10); err != nil || status(50) != "running" {
		t.Errorf("let start: %v, now %q", err, status(50))
	}
	if got := rec.took(); got != "AgentStarting 50 10 100 12" {
		t.Errorf("let start, it ran %q", got)
	}
	rec.fail = "AgentStarting"
	if err := r.TryStartAgain(ctx, 50, 10); !errors.Is(err, errHook) || status(50) != "running" {
		t.Errorf("refused: %v, now %q", err, status(50))
	}
	rec.took()
	if err := r.TryStartAgain(ctx, 51, 10); err != nil {
		t.Errorf("a sign-in: %v", err)
	}
	if err := r.TryStartAgain(ctx, 50, 11); !errors.Is(err, ErrNotFound) {
		t.Errorf("another account's: %v", err)
	}
	if got := rec.took(); got != "" {
		t.Errorf("a sign-in or another account's ran %q", got)
	}
	if err := db.Migrator().DropTable(&model.Session{}); err != nil {
		t.Fatal(err)
	}
	if err := r.TryStartAgain(ctx, 50, 10); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("no table: %v", err)
	}
}

// What an add-on does itself runs the others' hooks through Hooks.
func TestHooksOfWhatIsCreated(t *testing.T) {
	rec := &hookRec{}
	db, _ := hooked(t, rec)
	h := Hooks()
	if err := errors.Join(h.AccountCreated(db, addon.Account{ID: 7, Email: "ada@example.com"}), h.ObjectCreated(db, addon.Object{Type: addon.ObjectSkill, ID: 8, UserID: 7})); err != nil {
		t.Fatal(err)
	}
	if got := rec.took(); !strings.Contains(got, "AccountCreated 7 ada@example.com") || !strings.Contains(got, "ObjectCreated skill 8 7") {
		t.Errorf("ran %q", got)
	}
}

// A change that cannot take the accounts' lock is not made: it could land
// while an add-on moves them.
func TestDeleteAccount_AndOtherChangesNeedTheLock(t *testing.T) {
	forEachKept(t, func(t *testing.T, db *gorm.DB, r Repository) {
		if db.Name() != "postgres" {
			t.Skip("SQLite needs no lock")
		}
		migrateAll(t, db)
		ctx := context.Background()
		mustCreate(t, db, &model.User{ID: 7, Email: "a"}, &model.User{ID: 8, Email: "b"})
		if err := r.DeleteAccount(ctx, 8, dbT0); err != nil {
			t.Fatal(err)
		}
		if err := db.Callback().Raw().Before("gorm:raw").Register("test:lock", func(tx *gorm.DB) {
			if strings.Contains(tx.Statement.SQL.String(), "pg_advisory_xact_lock_shared") {
				_ = tx.AddError(errInjected)
			}
		}); err != nil {
			t.Fatal(err)
		}
		_, create := r.CreateUser(ctx, model.User{ID: 9, Email: "c"})
		_, update := r.UpdateUser(ctx, model.User{ID: 7, Email: "changed"})
		_, cleared := r.ClearDeletedAccount(ctx, 8, dbT0)
		for what, err := range map[string]error{"CreateUser": create, "UpdateUser": update, "DeleteAccount": r.DeleteAccount(ctx, 7, dbT0), "ClearDeletedAccount": cleared} {
			wantInjected(t, what, err)
		}
		if u, _ := userRow(t, db, 7); u.Email != "a" || u.DeletedAt.Valid || rowsOf(db, addontest.AccountsTable, "id = 9") != 0 {
			t.Errorf("changed without the lock: %+v", u)
		}
	})
}

func TestDeletedAccountsPassOnAFailure(t *testing.T) {
	withKept(t, testDeletedAccountsPassOnAFailure)
}

func testDeletedAccountsPassOnAFailure(t *testing.T, in func(*gorm.DB, Repository) Repository) {
	db, r := crudDB(t)
	r = in(db, r)
	migrateAll(t, db)
	ctx := context.Background()
	if err := db.Migrator().DropTable(addontest.AccountsTable); err != nil {
		t.Fatal(err)
	}
	_, since := r.ListAccountsDeletedSince(ctx, dbT0)
	_, clearing := r.ListAccountsToClear(ctx, dbT0, dbT0)
	_, list := r.SystemListUsers(ctx, []int64{5})
	_, clear := r.ClearDeletedAccount(ctx, 5, dbT0)
	off := NewWithAccounts(&mockDB{db: db}, accounts.RootOnly)
	if err := db.Migrator().DropTable(&model.AccountDeletion{}); err != nil {
		t.Fatal(err)
	}
	_, offClearing := off.ListAccountsToClear(ctx, dbT0, dbT0)
	_, offClear := off.ClearDeletedAccount(ctx, 5, dbT0)
	for what, err := range map[string]error{"ListAccountsDeletedSince": since, "ListAccountsToClear": clearing, "SystemListUsers": list,
		"ClearDeletedAccount": clear, "ListAccountsToClear, off": offClearing, "ClearDeletedAccount, off": offClear} {
		if err == nil || errors.Is(err, ErrNotFound) {
			t.Errorf("%s with no table to read: %v", what, err)
		}
	}
	// The account's row is asked for only once it is not among the deleted.
	db, r = crudDB(t)
	r = in(db, r)
	reads := 0
	if err := db.Callback().Query().Before("gorm:query").Register("test:second", func(tx *gorm.DB) {
		if reads++; reads == 2 {
			_ = tx.AddError(errInjected)
		}
	}); err != nil {
		t.Fatal(err)
	}
	_, clear = r.ClearDeletedAccount(ctx, 5, dbT0)
	wantInjected(t, "ClearDeletedAccount", clear)
}

// No ids are no accounts, one that is not there is not deleted, and who was
// deleted is not guessed where the record of it cannot be read.
func TestAccountReadsWithNothingToRead(t *testing.T) {
	db, r := crudDB(t)
	migrateAll(t, db)
	ctx := context.Background()
	if us, err := r.SystemListUsers(ctx, nil); err != nil || len(us) != 0 {
		t.Errorf("no ids: %+v, %v", us, err)
	}
	if err := r.DeleteAccount(ctx, 999, dbT0); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleting an account that is not there: %v", err)
	}
	if err := db.Migrator().DropTable(&model.AccountDeletion{}); err != nil {
		t.Fatal(err)
	}
	if ids, err := r.ListAccountsDeletedSince(ctx, dbT0); err == nil {
		t.Errorf("with no record: %v", ids)
	}
}

// A skill's write that fails is passed on, a new one or not.
func TestSaveSkillPassesOnAFailure(t *testing.T) {
	db, r := hooked(t, &hookRec{})
	failOn(t, db, "create", "skills")
	_, _, err := r.ReplaceSkill(context.Background(), model.Skill{ID: 20, UserID: 10, Name: "ship"}, true, nil, nil)
	wantInjected(t, "a new skill", err)
	failOn(t, db, "update", "skills")
	_, _, err = r.ReplaceSkill(context.Background(), model.Skill{ID: 20, UserID: 10, Name: "ship"}, false, nil, nil)
	wantInjected(t, "a skill that is there", err)
}

// With the add-on that keeps the accounts off, what a deleted account left is
// still deleted, by what is on record of it; an account that is there never is.
func TestClearDeletedAccount_WithItsStoreNotRead(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, _ Repository) {
		migrateAll(t, db)
		kept := keptByAddOn(t, db)
		off := NewWithAccounts(&mockDB{db: db}, accounts.RootOnly)
		ctx := context.Background()
		at, month := dbT0, dbT0.AddDate(0, 0, -30)
		for id, email := range map[int64]string{7: "a", 8: "b", 9: "c"} {
			mustCreate(t, db, &model.User{ID: id, Email: email}, &model.Workspace{ID: id * 100, UserID: id})
		}
		if err := kept.DeleteAccount(ctx, 7, at.AddDate(0, 0, -8)); err != nil {
			t.Fatal(err)
		}
		// On record though it is there, as in a database put back in part.
		mustCreate(t, db, &model.AccountDeletion{UserID: 8, DeletedAt: at})
		toClear := func(when string, r Repository, want ...int64) {
			t.Helper()
			if ids, err := r.ListAccountsToClear(ctx, at, month); err != nil || !slices.Equal(ids, want) {
				t.Errorf("%s, to clear: %v, %v, want %v", when, ids, err, want)
			}
		}
		toClear("off", off, 7, 8)
		if _, err := off.ClearDeletedAccount(ctx, 7, at); err != nil {
			t.Fatal(err)
		}
		if _, err := off.ClearDeletedAccount(ctx, 9, at); !errors.Is(err, ErrNotFound) {
			t.Errorf("one nothing says was deleted: %v", err)
		}
		if _, err := kept.ClearDeletedAccount(ctx, 8, at); !errors.Is(err, ErrNotFound) {
			t.Errorf("one that is there: %v", err)
		}
		if n := countRows(db, &model.Workspace{}, "user_id = 7"); n != 0 {
			t.Error("the deleted account's workspace is left")
		}
		if n := countRows(db, &model.Workspace{}, "user_id IN (8, 9)"); n != 2 {
			t.Errorf("%d workspaces of the others left, want 2", n)
		}
		if err := db.Where("user_id = 8").Delete(&model.AccountDeletion{}).Error; err != nil {
			t.Fatal(err)
		}
		toClear("off, cleared", off)
		// On again, its own row says it was never cleared.
		toClear("on again", kept, 7)
		if _, err := kept.ClearDeletedAccount(ctx, 7, at); err != nil {
			t.Fatal(err)
		}
		toClear("on again, cleared", kept)
	})
}

// Root is made with no hook run: no store an add-on reads has it.
func TestAccountCreatedHook_NotForARootWithNoRow(t *testing.T) {
	withKept(t, func(t *testing.T, in func(*gorm.DB, Repository) Repository) {
		rec := &hookRec{}
		db, r := hooked(t, rec)
		r = in(db, r)
		if _, err := r.CreateUser(context.Background(), model.User{ID: rootaccount.ID, Email: rootaccount.Email, CreatedAt: dbT0}); err != nil {
			t.Fatal(err)
		}
		if got := rec.took(); strings.Contains(got, "AccountCreated") {
			t.Errorf("root was heard of: %s", got)
		}
	})
}

// The hooks of a clearing read when the account was deleted, whether or not
// the store that has its row is read, and for one deleted by a release that
// recorded nothing once a start has recorded it.
func TestAccountsDeletedAtInHooks(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, _ Repository) {
		migrateAll(t, db)
		kept := keptByAddOn(t, db)
		off := NewWithAccounts(&mockDB{db: db}, accounts.RootOnly)
		ctx, at := context.Background(), dbT0.AddDate(0, 0, -8)
		for id, email := range map[int64]string{7: "a", 8: "b"} {
			mustCreate(t, db, &model.User{ID: id, Email: email}, &model.Workspace{ID: id * 100, UserID: id})
			if err := kept.DeleteAccount(ctx, id, at); err != nil {
				t.Fatal(err)
			}
		}
		// As a release that kept no record left one of them.
		if err := errors.Join(db.Where("user_id = 8").Delete(&model.AccountDeletion{}).Error,
			db.Table(addontest.AccountsTable).Where("id = 8").UpdateColumn("deleted_at", at).Error); err != nil {
			t.Fatal(err)
		}
		var seen []string
		read := func(tx *gorm.DB, hook string, userID int64) error {
			got, err := addon.AccountsDeletedAt(tx, []int64{userID, 999})
			seen = append(seen, fmt.Sprintf("%s %d %d %v", hook, userID, len(got), got[userID].Equal(at)))
			return err
		}
		SetHooks([]addon.Hooks{{
			WorkspaceDeleting: func(tx *gorm.DB, _, userID int64, _ time.Time) error { return read(tx, "workspace", userID) },
			AccountDeleted:    func(tx *gorm.DB, userID int64, _ time.Time) error { return read(tx, "account", userID) },
		}})
		t.Cleanup(func() { SetHooks(nil) })
		// With its store not read it is cleared by the record; on again, by its row.
		if _, err := off.ClearDeletedAccount(ctx, 7, dbT0); err != nil {
			t.Fatal(err)
		}
		if _, err := kept.ClearDeletedAccount(ctx, 8, dbT0); err != nil {
			t.Fatal(err)
		}
		want := []string{"workspace 7 1 true", "account 7 1 true", "workspace 8 1 true", "account 8 1 true"}
		if !slices.Equal(seen, want) {
			t.Errorf("the hooks read %q, want %q", seen, want)
		}
	})
}

// With the store unreadable, what the server recorded itself is still listed
// beside the error.
func TestDeletionsRecordedAreListedWithoutTheStore(t *testing.T) {
	withKept(t, testDeletionsRecordedAreListedWithoutTheStore)
}

func testDeletionsRecordedAreListedWithoutTheStore(t *testing.T, in func(*gorm.DB, Repository) Repository) {
	db, r := crudDB(t)
	r = in(db, r)
	migrateAll(t, db)
	if err := db.Create(&model.AccountDeletion{UserID: 7, DeletedAt: dbT0}).Error; err != nil {
		t.Fatal(err)
	}
	failOn(t, db, "query", addontest.AccountsTable)
	ids, err := r.ListAccountsDeletedSince(context.Background(), dbT0)
	wantInjected(t, "ListAccountsDeletedSince", err)
	if !slices.Equal(ids, []int64{7}) {
		t.Errorf("listed %v", ids)
	}
}

// rowsOf counts the rows of the table where says.
func rowsOf(db *gorm.DB, table, where string) int64 {
	var n int64
	db.Table(table).Where(where).Count(&n)
	return n
}
