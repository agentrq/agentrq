// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addon/addontest"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/accounts"
)

// eachStore runs fn with the accounts in the users table, then with an add-on
// keeping them. fn passes the database it made, and its repository, to in,
// and goes on with the repository in answers.
func eachStore(t *testing.T, fn func(t *testing.T, in func(*gorm.DB, Repository) Repository)) {
	t.Helper()
	t.Run("users", func(t *testing.T) {
		fn(t, func(_ *gorm.DB, r Repository) Repository { return r })
	})
	t.Run("add-on", func(t *testing.T) {
		fn(t, func(db *gorm.DB, _ Repository) Repository { return keptByAddOn(t, db) })
	})
}

// forEachStore is forEachDB with each store.
func forEachStore(t *testing.T, fn func(t *testing.T, db *gorm.DB, r Repository)) {
	t.Helper()
	eachStore(t, func(t *testing.T, in func(*gorm.DB, Repository) Repository) {
		forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) { fn(t, db, in(db, r)) })
	})
}

// keptByAddOn has an add-on keep the database's accounts, the users table gone.
func keptByAddOn(t *testing.T, db *gorm.DB) Repository {
	t.Helper()
	if err := errors.Join(addontest.Accounts{}.Migrate(db), db.AutoMigrate(&model.ServerRegion{})); err != nil {
		t.Fatal(err)
	}
	if err := addontest.MoveAccounts(db, accounts.Hold); err != nil {
		t.Fatal(err)
	}
	return NewWithAccounts(&mockDB{db: db}, func() addon.Accounts { return keptAccounts })
}

// keptAccounts is the store of keptByAddOn.
var keptAccounts = accounts.WithRoot(addontest.Accounts{})

// storeOf is the store the test's database has.
func storeOf(db *gorm.DB) addon.Accounts {
	if db.Migrator().HasTable(addon.AccountsTable) {
		return accounts.Users()
	}
	return keptAccounts
}

// Making an account runs AccountCreated in its transaction, whichever store
// keeps it.
func TestAccountCreatedHook(t *testing.T) {
	eachStore(t, func(t *testing.T, in func(*gorm.DB, Repository) Repository) {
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
		{"skill", func() error { _, _, err := r.ReplaceSkill(ctx, skill, file, nil); return err }, &model.Skill{}, 20, addon.ObjectSkill},
		{"skill by a file", func() error {
			_, _, _, err := r.UpsertSkillFile(ctx, added, model.SkillFile{ID: 41, Path: "SKILL.md", SHA256: "1"}, nil, nil)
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
		"skill": func() error { _, _, err := r.ReplaceSkill(ctx, skill, file, nil); return err },
		"skill by a file": func() error {
			_, _, _, err := r.UpsertSkillFile(ctx, added, model.SkillFile{ID: 42, Path: "a.md", SHA256: "2"}, nil, nil)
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
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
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
		if u, _ := userRow(t, db, 7); u.Email != "a" || u.DeletedAt.Valid || countRows(db, &model.User{}, "id = 9") != 0 {
			t.Errorf("changed without the lock: %+v", u)
		}
	})
}

func TestDeletedAccountsPassOnAFailure(t *testing.T) {
	db, r := crudDB(t)
	migrateAll(t, db)
	ctx := context.Background()
	if err := db.Migrator().DropTable(&model.User{}); err != nil {
		t.Fatal(err)
	}
	_, since := r.ListAccountsDeletedSince(ctx, dbT0)
	_, clearing := r.ListAccountsToClear(ctx, dbT0, dbT0)
	_, list := r.SystemListUsers(ctx, []int64{5})
	for what, err := range map[string]error{"ListAccountsDeletedSince": since, "ListAccountsToClear": clearing, "SystemListUsers": list} {
		if err == nil {
			t.Errorf("%s with no table to read worked", what)
		}
	}
}

// A skill's write that cannot tell a new skill from an old one is not made.
func TestSaveSkillPassesOnAFailure(t *testing.T) {
	db, r := hooked(t, &hookRec{})
	failOn(t, db, "query", "skills")
	_, _, err := r.ReplaceSkill(context.Background(), model.Skill{ID: 20, UserID: 10, Name: "ship"}, nil, nil)
	wantInjected(t, "ReplaceSkill", err)
	if err := saveSkill(db, &model.Skill{ID: 20}); !errors.Is(err, errInjected) {
		t.Errorf("saveSkill: %v", err)
	}
}
