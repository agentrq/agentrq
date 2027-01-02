// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package accounts

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addon/addontest"
	"github.com/agentrq/agentrq/backend/internal/data/dataerr"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
)

func open(t *testing.T, d gorm.Dialector) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(d, &gorm.Config{TranslateError: true, Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

var errBoom = errors.New("boom")

// eachDB runs fn on an empty SQLite file and, when AGENTRQ_TEST_POSTGRES_DSN
// names a Postgres, on an empty database of it.
func eachDB(t *testing.T, fn func(t *testing.T, db *gorm.DB)) {
	t.Helper()
	t.Run("sqlite", func(t *testing.T) { fn(t, emptySQLite(t)) })
	dsn := os.Getenv("AGENTRQ_TEST_POSTGRES_DSN")
	if dsn == "" {
		return
	}
	t.Run("postgres", func(t *testing.T) {
		admin := open(t, postgres.Open(dsn))
		name := fmt.Sprintf("accounts_%d", time.Now().UnixNano())
		must(t, admin.Exec("CREATE DATABASE "+name).Error)
		t.Cleanup(func() { admin.Exec("DROP DATABASE " + name + " WITH (FORCE)") })
		fn(t, open(t, postgres.Open(dsn+" dbname="+name)))
	})
}

func emptySQLite(t *testing.T) *gorm.DB {
	t.Helper()
	return open(t, sqlite.Open("file:"+filepath.Join(t.TempDir(), "a.db")+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_txlock=immediate"))
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// oldRow is an account as an earlier release wrote it in the users table.
func oldRow(db *gorm.DB, a addon.Account) error {
	u := ToModel(a)
	return db.Create(&u).Error
}

// Every store with rows is what addon.Accounts says, an add-on's with root's
// account around it too.
func TestStores(t *testing.T) {
	for name, s := range map[string]addon.Accounts{"add-on": addontest.Accounts{}, "add-on with root": WithRoot(addontest.Accounts{})} {
		t.Run(name, func(t *testing.T) {
			eachDB(t, func(t *testing.T, db *gorm.DB) {
				must(t, addontest.Accounts{}.Migrate(db))
				addontest.CheckAccounts(t, db, s)
			})
		})
	}
}

func TestStoresPassOnAFailure(t *testing.T) {
	db := emptySQLite(t) // no table of either
	for name, s := range map[string]addon.Accounts{"add-on": WithRoot(addontest.Accounts{})} {
		_, get := s.Get(db, 5)
		_, list := s.List(db, []int64{1, 5})
		_, count := s.CountEmails(db, []string{"a"})
		for what, err := range map[string]error{"Get": get, "List": list, "CountEmails": count, "Lock": s.Lock(db, 5), "Create": s.Create(db, addon.Account{ID: 5})} {
			if err == nil || errors.Is(err, addon.ErrNotFound) {
				t.Errorf("%s %s with no table: %v, want the database's error", name, what, err)
			}
		}
	}
}

// Root is account 1 whatever the store holds, once it is made, and takes no
// seat of it.
func TestRootAccount(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		must(t, errors.Join(addontest.Accounts{}.Migrate(db), db.AutoMigrate(&model.RootAccount{})))
		kept := WithRoot(addontest.Accounts{})
		must(t, kept.Create(db, addon.Account{ID: 5, Email: "ada@example.com"}))
		made := time.Date(2026, 1, 2, 3, 4, 5, 678000, time.UTC)
		for _, there := range []bool{false, true} {
			if there {
				must(t, kept.Create(db, addon.Account{ID: 1, Email: rootaccount.Email, Name: "x", CreatedAt: made}))
				if err := kept.Create(db, addon.Account{ID: 1, Email: rootaccount.Email}); err == nil {
					t.Error("root was made twice")
				}
			}
			var roots int64
			if there {
				roots = 1
			}
			for name, tc := range map[string]struct {
				s      addon.Accounts
				others int64
			}{"add-on": {kept, 1}, "root only": {RootOnly(), 0}} {
				name = fmt.Sprintf("%s, root made %v", name, there)
				for how, read := range map[string]func() (addon.Account, error){
					"Get":         func() (addon.Account, error) { return tc.s.Get(db, addon.RootAccountID) },
					"ByEmail":     func() (addon.Account, error) { return tc.s.ByEmail(db, rootaccount.Email) },
					"ByEmailFold": func() (addon.Account, error) { return tc.s.ByEmailFold(db, "ROOT@agentrq.local") },
				} {
					a, err := read()
					if !there {
						if !errors.Is(err, addon.ErrNotFound) {
							t.Errorf("%s, %s: %+v, %v, want ErrNotFound", name, how, a, err)
						}
						continue
					}
					if err != nil || a.ID != 1 || a.Email != rootaccount.Email || a.Name != rootaccount.Name || !a.CreatedAt.Equal(made) || a.DeletedAt != nil {
						t.Errorf("%s, %s: %+v, %v", name, how, a, err)
					}
				}
				if as, err := tc.s.List(db, []int64{1, 5}); err != nil || int64(len(as)) != tc.others+roots {
					t.Errorf("%s, List: %+v, %v", name, as, err)
				}
				if n, err := tc.s.Count(db); err != nil || n != tc.others {
					t.Errorf("%s, Count: %d, %v", name, n, err)
				}
				if n, err := tc.s.CountEmails(db, []string{rootaccount.Email, "ada@example.com"}); err != nil || n != tc.others+roots {
					t.Errorf("%s, CountEmails: %d, %v", name, n, err)
				}
				if n, err := tc.s.CountEmails(db, []string{rootaccount.Email}); err != nil || n != roots {
					t.Errorf("%s, CountEmails of root: %d, %v", name, n, err)
				}
				at := time.Now()
				for what, err := range map[string]error{
					"Create by id":             tc.s.Create(db, addon.Account{ID: 1, Email: "x"}),
					"Create by address":        tc.s.Create(db, addon.Account{ID: 9, Email: rootaccount.Email}),
					"Create by another case":   tc.s.Create(db, addon.Account{ID: 1, Email: "Root@AgentRQ.local"}),
					"UpdateProfile":            tc.s.UpdateProfile(db, addon.Account{ID: 1, Email: "x"}),
					"UpdateProfile to address": tc.s.UpdateProfile(db, addon.Account{ID: 5, Email: rootaccount.Email}),
					"MarkDeleted":              tc.s.MarkDeleted(db, addon.Account{ID: 1, DeletedAt: &at}),
				} {
					if !errors.Is(err, ErrRootAccount) {
						t.Errorf("%s, %s: %v, want ErrRootAccount", name, what, err)
					}
				}
				if _, err := tc.s.Deleted(db, 1); !errors.Is(err, addon.ErrNotFound) {
					t.Errorf("%s, Deleted of root: %v", name, err)
				}
				if err := db.Transaction(func(tx *gorm.DB) error { return tc.s.Lock(tx, 1) }); (err == nil) != there || err != nil && !errors.Is(err, addon.ErrNotFound) {
					t.Errorf("%s, Lock of root: %v", name, err)
				}
			}
		}
	})
	db := emptySQLite(t) // with no table
	_, get := RootOnly().Get(db, 1)
	_, list := RootOnly().List(db, []int64{1})
	_, count := RootOnly().CountEmails(db, []string{rootaccount.Email})
	for what, err := range map[string]error{"Get": get, "List": list, "CountEmails": count} {
		if err == nil || errors.Is(err, addon.ErrNotFound) {
			t.Errorf("%s with no table: %v, want the database's error", what, err)
		}
	}
}

// Root was made when its row in the users table says, once that is gone too;
// where nothing says, when a start finds it has a workspace, once.
func TestRecordRoot(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		must(t, db.AutoMigrate(&model.User{}, &model.Workspace{}, &model.MergedWorkspace{}, &model.RootAccount{}))
		at := func() time.Time {
			t.Helper()
			must(t, RecordRoot(db))
			a, err := RootOnly().Get(db, 1)
			if err != nil && !errors.Is(err, addon.ErrNotFound) {
				t.Fatal(err)
			}
			return a.CreatedAt
		}
		if got := at(); !got.IsZero() {
			t.Errorf("no root, made %v", got)
		}
		made := time.Date(2026, 1, 2, 3, 4, 5, 678000, time.UTC)
		must(t, oldRow(db, addon.Account{ID: 1, Email: rootaccount.Email, CreatedAt: made}))
		for range 2 {
			if got := at(); !got.Equal(made) {
				t.Errorf("made %v, want %v", got, made)
			}
		}
		made = made.Add(time.Hour)
		must(t, db.Model(&model.User{}).Where("id = 1").UpdateColumn("created_at", made).Error)
		if got := at(); !got.Equal(made) {
			t.Errorf("the row's time is %v, recorded %v", made, got)
		}
		must(t, db.Migrator().DropTable(&model.User{}))
		if got := at(); !got.Equal(made) {
			t.Errorf("with the table gone %v, want %v", got, made)
		}

		must(t, db.Where("id = 1").Delete(&model.RootAccount{}).Error)
		must(t, db.Create(&model.Workspace{ID: 8, UserID: 5}).Error)
		if got := at(); !got.IsZero() {
			t.Errorf("only somebody else has a workspace, root made %v", got)
		}
		must(t, db.Create(&model.Workspace{ID: 9, UserID: 1}).Error)
		first := at()
		if again := at(); first.IsZero() || !again.Equal(first) {
			t.Errorf("made %v, then %v", first, again)
		}
	})
}

// With the accounts moved and the add-on off, nobody but root is there, and
// nobody can sign up.
func TestRootOnly(t *testing.T) {
	s, at := RootOnly(), time.Now()
	_, get := s.Get(nil, 5)
	_, byEmail := s.ByEmail(nil, "a")
	_, byEmailFold := s.ByEmailFold(nil, "a")
	_, deleted := s.Deleted(nil, 5)
	for what, err := range map[string]error{
		"Get": get, "ByEmail": byEmail, "ByEmailFold": byEmailFold, "Deleted": deleted, "Lock": s.Lock(nil, 5),
		"UpdateProfile": s.UpdateProfile(nil, addon.Account{ID: 5}), "MarkDeleted": s.MarkDeleted(nil, addon.Account{ID: 5, DeletedAt: &at}),
		"MarkCleared": s.MarkCleared(nil, addon.Account{ID: 5, ClearedAt: &at}),
	} {
		if !errors.Is(err, addon.ErrNotFound) {
			t.Errorf("%s: %v, want ErrNotFound", what, err)
		}
	}
	if err := s.Create(nil, addon.Account{ID: 5, Email: "a"}); !errors.Is(err, dataerr.ErrNoSignUp) {
		t.Errorf("Create: %v, want ErrNoSignUp", err)
	}
	if as, err := s.DeletedSince(nil, time.Time{}); err != nil || len(as) != 0 {
		t.Errorf("DeletedSince: %v, %v", as, err)
	}
	if ids, err := s.IDs(nil, 0, 10); err != nil || len(ids) != 0 {
		t.Errorf("IDs: %v, %v", ids, err)
	}
}

// A new database gets no users table, and root's account alone.
func TestANewDatabaseHasNoUsersTable(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		for range 2 {
			must(t, Upgrade(db))
			must(t, db.AutoMigrate(&model.Workspace{}, &model.MergedWorkspace{}, &model.AccountDeletion{}, &model.RootAccount{}))
		}
		if s, err := Choose(db, nil); err != nil || s != RootOnly() {
			t.Errorf("the store: %#v, %v", s, err)
		}
		kept := addontest.Accounts{}
		if s, err := Choose(db, kept); err != nil || s != WithRoot(kept) {
			t.Errorf("with an add-on keeping the accounts: %#v, %v", s, err)
		}
		if has, err := Any(db); err != nil || has {
			t.Errorf("anyone here = %v, %v", has, err)
		}
		must(t, db.Create(&model.Workspace{ID: 1, UserID: 1}).Error)
		if k, err := Unused(db); err != nil || k != (Kept{}) {
			t.Errorf("with root alone, unused: %+v, %v", k, err)
		}
		if id, err := MoveRoot(db); id != 0 || err != nil {
			t.Errorf("MoveRoot: %d, %v", id, err)
		}
		must(t, errors.Join(RecordDeletions(db), RecordRoot(db)))
		if db.Migrator().HasTable(addon.AccountsTable) {
			t.Error("the users table was made")
		}
	})
}

// A database with the users table of an earlier release: kept, counted, and
// moved by an add-on, after which the table is never made again.
func TestAnEarlierDatabaseKeepsItsUsers(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		kept := addontest.Accounts{}
		is := func(when string, byAddOn, want addon.Accounts) {
			t.Helper()
			got, err := Choose(db, byAddOn)
			if err != nil || got != want {
				t.Errorf("%s: %#v, %v, want %#v", when, got, err, want)
			}
		}
		unused := func(when string, want Kept) {
			t.Helper()
			if got, err := Unused(db); err != nil || got != want {
				t.Errorf("%s, unused: %+v, %v, want %+v", when, got, err, want)
			}
		}
		anyone := func(when string, want bool) {
			t.Helper()
			if got, err := Any(db); err != nil || got != want {
				t.Errorf("%s: anyone here = %v, %v", when, got, err)
			}
		}
		must(t, db.AutoMigrate(&model.User{}, &model.Workspace{}, &model.MergedWorkspace{}, &model.ServerRegion{}, &model.AccountDeletion{}, &model.RootAccount{}))
		anyone("an empty table", false)
		// Root signed in since the upgrade, and has a workspace only.
		must(t, db.Create(&model.Workspace{ID: 7, UserID: 1}).Error)
		anyone("an empty table and a workspace", true)
		if _, err := Choose(db, kept); !errors.Is(err, ErrNotMoved) {
			t.Errorf("an add-on beside the table: %v, want ErrNotMoved", err)
		}
		is("with no add-on", nil, RootOnly())
		must(t, oldRow(db, addon.Account{ID: 1, Email: rootaccount.Email}))
		unused("root alone", Kept{})
		at := time.Now().UTC().Truncate(time.Millisecond)
		must(t, oldRow(db, addon.Account{ID: 5, Email: "deleted-5", DeletedAt: &at}))
		must(t, oldRow(db, addon.Account{ID: 6, Email: "ada@example.com"}))
		must(t, oldRow(db, addon.Account{ID: 8, Email: "bob@example.com"}))
		anyone("with accounts", true)
		unused("with people", Kept{Accounts: 2})

		must(t, kept.Migrate(db))
		must(t, addontest.MoveAccounts(db, Hold))
		must(t, addontest.MoveAccounts(db, Hold))
		must(t, Upgrade(db))
		if db.Migrator().HasTable(addon.AccountsTable) {
			t.Error("the table an add-on dropped was made again")
		}
		is("after the move", kept, WithRoot(kept))
		is("with the add-on off", nil, RootOnly())
		if n, err := kept.Count(db); err != nil || n != 2 {
			t.Errorf("accounts moved: %d, %v, want Ada's and Bob's", n, err)
		}
		if a, err := kept.Deleted(db, 5); err != nil || !a.DeletedAt.Equal(at) {
			t.Errorf("the deleted account moved: %+v, %v", a, err)
		}
		must(t, db.Where("id = 7").Delete(&model.Workspace{}).Error)
		anyone("moved, with no workspace", false)
		unused("moved, with no workspace", Kept{})
		// A deleted account's workspace, still there to be cleared, is nobody's
		// to come back to.
		for id, owner := range map[int64]int64{1: 6, 2: 6, 3: 8, 4: 1, 5: 5} {
			must(t, db.Create(&model.Workspace{ID: id, UserID: owner, Name: fmt.Sprint(id)}).Error)
		}
		anyone("moved, with a workspace", true)
		unused("moved", Kept{Accounts: 2, Moved: true})
		if id, err := MoveRoot(db); id != 0 || err != nil {
			t.Errorf("MoveRoot with no table: %d, %v", id, err)
		}
	})
}

// A users table from before account deletion gets the columns and the index it
// lacks, and keeps its rows; one that has some of them gets the rest.
func TestUpgrade(t *testing.T) {
	// The table as v0.28.3 and older made it.
	type oldUser struct {
		ID        int64 `gorm:"primaryKey;autoIncrement:false"`
		CreatedAt time.Time
		UpdatedAt time.Time
		Email     string `gorm:"type:varchar(255);uniqueIndex:idx_users_email"`
		Name      string `gorm:"type:varchar(255)"`
		Picture   string `gorm:"type:text"`
	}
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		must(t, db.Table("users").AutoMigrate(&oldUser{}))
		made := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
		must(t, db.Table("users").Create(&oldUser{ID: 5, CreatedAt: made, UpdatedAt: made, Email: "ada@example.com", Name: "Ada", Picture: "p"}).Error)
		upgraded := func(when string) {
			t.Helper()
			for range 2 {
				must(t, Upgrade(db))
			}
			m := db.Migrator()
			if !m.HasColumn(&model.User{}, "DeletedAt") || !m.HasColumn(&model.User{}, "ClearedAt") || !m.HasIndex(&model.User{}, deletedAtIndex) {
				t.Errorf("%s: the table lacks a column or the index", when)
			}
			var u model.User
			must(t, db.Where("id = 5").Take(&u).Error)
			if u.Email != "ada@example.com" || u.Name != "Ada" || u.Picture != "p" || !u.CreatedAt.Equal(made) || u.DeletedAt.Valid || u.ClearedAt != nil {
				t.Errorf("%s: the row is %+v", when, u)
			}
		}
		upgraded("an old table")
		// A start stopped part way leaves some of them.
		must(t, db.Exec("DROP INDEX "+deletedAtIndex).Error)
		upgraded("without the index")
		must(t, db.Migrator().DropColumn(&model.User{}, "ClearedAt"))
		upgraded("without a column")
	})
}

// A step that fails stops the start.
func TestUpgradeFails(t *testing.T) {
	for _, sql := range []string{"ALTER TABLE", "CREATE INDEX"} {
		db := emptySQLite(t)
		must(t, db.Exec("CREATE TABLE users (id bigint)").Error)
		must(t, db.Callback().Raw().Before("gorm:raw").Register("test:fail", func(tx *gorm.DB) {
			if strings.HasPrefix(tx.Statement.SQL.String(), sql) {
				_ = tx.AddError(errBoom)
			}
		}))
		if err := Upgrade(db); !errors.Is(err, errBoom) {
			t.Errorf("with %s failing: %v", sql, err)
		}
	}
}

// A database that does not answer is not one whose accounts moved: that would
// leave everybody but root without one.
func TestAFailedReadIsNotAMissingTable(t *testing.T) {
	db := emptySQLite(t)
	sqlDB, err := db.DB()
	must(t, err)
	must(t, sqlDB.Close())
	_, choose := Choose(db, addontest.Accounts{})
	_, anyone := Any(db)
	_, root := MoveRoot(db)
	_, unused := Unused(db)
	for what, err := range map[string]error{"Choose": choose, "Any": anyone, "MoveRoot": root, "Unused": unused, "Upgrade": Upgrade(db), "RecordRoot": RecordRoot(db), "RecordDeletions": RecordDeletions(db)} {
		if err == nil {
			t.Errorf("%s on a closed database worked", what)
		}
	}
}

func TestMoveRoot(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		must(t, db.AutoMigrate(&model.User{}))
		is := func(when string, want int64) {
			t.Helper()
			if id, err := MoveRoot(db); err != nil || id != want {
				t.Errorf("%s: %d, %v, want %d", when, id, err, want)
			}
		}
		is("no root", 0)
		must(t, oldRow(db, addon.Account{ID: 77, Email: rootaccount.Email}))
		is("root with another id", 77)
		is("root moved", 0)
		must(t, db.Model(&model.User{}).Where("id = 1").UpdateColumn("email", "ada@example.com").Error)
		if _, err := MoveRoot(db); !errors.Is(err, ErrRootIDTaken) {
			t.Errorf("a taken id: %v", err)
		}
	})
	db := emptySQLite(t)
	must(t, db.Exec("CREATE TABLE users (id bigint)").Error)
	if _, err := MoveRoot(db); err == nil {
		t.Error("a table with no address was read")
	}
	db = emptySQLite(t)
	must(t, db.Exec("CREATE TABLE users (email text)").Error)
	if _, err := MoveRoot(db); err == nil {
		t.Error("a table with no id was read")
	}
}

// While an add-on holds the accounts no change to one lands, and it waits for
// those under way; changes do not wait for each other.
func TestHold(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		must(t, db.AutoMigrate(&model.User{}, &model.ServerRegion{}, &model.AccountDeletion{}, &model.RootAccount{}))
		change := func(id int64) error {
			return db.Transaction(func(tx *gorm.DB) error {
				if err := Share(tx); err != nil {
					return err
				}
				return oldRow(tx, addon.Account{ID: id, Email: fmt.Sprint(id)})
			})
		}
		waits := func(what string, run func() error, until func(started func()) error) {
			t.Helper()
			done := make(chan error, 1)
			err := until(func() {
				go func() { done <- run() }()
				select {
				case err := <-done:
					t.Errorf("%s did not wait: %v", what, err)
					done <- err
				case <-time.After(300 * time.Millisecond):
				}
			})
			must(t, err)
			must(t, <-done)
		}
		waits("a sign-up behind the mover", func() error { return change(1) }, func(started func()) error {
			return db.Transaction(func(tx *gorm.DB) error {
				if err := Hold(tx); err != nil {
					return err
				}
				started()
				return nil
			})
		})
		waits("the mover behind a sign-up", func() error { return db.Transaction(Hold) }, func(started func()) error {
			return db.Transaction(func(tx *gorm.DB) error {
				if err := Share(tx); err != nil {
					return err
				}
				if err := oldRow(tx, addon.Account{ID: 2, Email: "2"}); err != nil {
					return err
				}
				started()
				return nil
			})
		})
		if db.Name() == "postgres" {
			must(t, db.Transaction(func(tx *gorm.DB) error {
				if err := Share(tx); err != nil {
					return err
				}
				return change(3) // on another connection, beside this one
			}))
		}
		var ids []int64
		must(t, db.Model(&model.User{}).Order("id").Pluck("id", &ids).Error)
		if !slices.Contains(ids, 1) || !slices.Contains(ids, 2) {
			t.Errorf("accounts %v", ids)
		}

		// A release from before the lock takes no Share: it still waits, and
		// what it deleted is on record once the mover holds the accounts.
		old := func(id int64) error { return oldRow(db, addon.Account{ID: id, Email: fmt.Sprint(id)}) }
		at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
		must(t, db.Model(&model.User{}).Where("id = 2").UpdateColumn("deleted_at", at).Error)
		waits("an older release's sign-up", func() error { return old(4) }, func(started func()) error {
			return db.Transaction(func(tx *gorm.DB) error {
				if err := Hold(tx); err != nil {
					return err
				}
				var d model.AccountDeletion
				if err := tx.Where("user_id = 2").Take(&d).Error; err != nil || !d.DeletedAt.Equal(at) {
					t.Errorf("deleted by an older release: %+v, %v", d, err)
				}
				started()
				return nil
			})
		})
		// Behind the move it fails, rather than make an account nothing reads.
		lost := make(chan error, 1)
		must(t, db.Transaction(func(tx *gorm.DB) error {
			if err := Hold(tx); err != nil {
				return err
			}
			go func() { lost <- old(5) }()
			select {
			case err := <-lost:
				t.Errorf("an older release's sign-up did not wait for the move: %v", err)
				lost <- err
			case <-time.After(300 * time.Millisecond):
			}
			return tx.Migrator().DropTable(&model.User{})
		}))
		if err := <-lost; err == nil {
			t.Error("an older release signed up into the table that was moved")
		}
		must(t, db.Transaction(Hold)) // nothing left to lock or to record
	})
}

// Root made after this start by a release without the accounts' store is on
// record once the mover holds the accounts, before its row goes.
func TestHoldRecordsRoot(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		must(t, db.AutoMigrate(&model.User{}, &model.ServerRegion{}, &model.AccountDeletion{}, &model.RootAccount{}))
		must(t, db.Create(&model.User{ID: rootaccount.ID, Email: rootaccount.Email}).Error)
		must(t, db.Transaction(Hold))
		must(t, db.Migrator().DropTable(&model.User{}))
		if a, err := RootOnly().Get(db, rootaccount.ID); err != nil || a.Email != rootaccount.Email {
			t.Errorf("root after the move: %+v, %v", a, err)
		}
	})
}

// Accounts deleted before deletions were recorded are recorded at a start,
// each once, and what is on record already stays.
func TestRecordDeletions(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		must(t, db.AutoMigrate(&model.User{}, &model.AccountDeletion{}))
		at := time.Date(2026, 1, 2, 3, 4, 5, 678000, time.UTC)
		later := at.Add(time.Hour)
		must(t, oldRow(db, addon.Account{ID: 5, Email: "ada@example.com"}))
		must(t, oldRow(db, addon.Account{ID: 6, Email: "deleted-6", DeletedAt: &at, ClearedAt: &later}))
		must(t, oldRow(db, addon.Account{ID: 7, Email: "deleted-7", DeletedAt: &at}))
		must(t, db.Create(&model.AccountDeletion{UserID: 7, DeletedAt: later}).Error)
		for range 2 {
			must(t, RecordDeletions(db))
			var got []model.AccountDeletion
			must(t, db.Order("user_id").Find(&got).Error)
			if len(got) != 2 || got[0].UserID != 6 || !got[0].DeletedAt.Equal(at) || got[0].ClearedAt == nil || !got[0].ClearedAt.Equal(later) ||
				got[1].UserID != 7 || !got[1].DeletedAt.Equal(later) {
				t.Errorf("on record: %+v", got)
			}
			must(t, db.Migrator().DropTable(&model.User{})) // then with the table gone
		}
	})
}

func TestCurrent(t *testing.T) {
	c := &Current{}
	if c.Store() != RootOnly() {
		t.Errorf("before any is set: %#v", c.Store())
	}
	c.Set(WithRoot(addontest.Accounts{}))
	if c.Store() != WithRoot(addontest.Accounts{}) {
		t.Errorf("the one set: %#v", c.Store())
	}
}

// What the add-on API says of root and of the table is what the server uses.
func TestThePublicNames(t *testing.T) {
	if addon.RootAccountID != rootaccount.ID {
		t.Errorf("addon.RootAccountID is %d, the server's %d", addon.RootAccountID, rootaccount.ID)
	}
	db := emptySQLite(t)
	must(t, db.AutoMigrate(&model.User{}))
	if there, err := hasTable(db, addon.AccountsTable); err != nil || !there {
		t.Errorf("addon.AccountsTable is no table of the server's: %v", err)
	}
}

func TestModelsAndBack(t *testing.T) {
	at := time.Now()
	for _, a := range []addon.Account{{ID: 1, Email: "a", Name: "b", Picture: "c", CreatedAt: at, UpdatedAt: at}, {ID: 2, DeletedAt: &at, ClearedAt: &at}} {
		back := FromModel(ToModel(a))
		if back.DeletedAt != nil && a.DeletedAt != nil && back.DeletedAt.Equal(*a.DeletedAt) {
			back.DeletedAt = a.DeletedAt
		}
		if back != a {
			t.Errorf("%+v came back as %+v", a, back)
		}
	}
}

func TestErrors(t *testing.T) {
	if ErrNotMoved.Error() != string(ErrNotMoved) {
		t.Error(ErrNotMoved)
	}
}

// A move waits for an instance that migrates, which alters the table it has
// just seen; whether anyone is here waits for the move.
func TestHoldAndItsWaiters(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		if db.Name() != "postgres" {
			t.Skip("SQLite has one writer at a time")
		}
		must(t, db.AutoMigrate(&model.User{}, &model.ServerRegion{}, &model.AccountDeletion{}, &model.Workspace{}, &model.MergedWorkspace{}))
		must(t, oldRow(db, addon.Account{ID: 5, Email: "ada@example.com"}))
		notYet := func(what string, done chan error) {
			t.Helper()
			select {
			case err := <-done:
				t.Errorf("%s did not wait: %v", what, err)
				done <- err
			case <-time.After(300 * time.Millisecond):
			}
		}

		moved := make(chan error, 1)
		must(t, db.Connection(func(pinned *gorm.DB) error {
			conn := pinned.Session(&gorm.Session{NewDB: true})
			must(t, conn.Exec("SELECT pg_advisory_lock(?)", MigrationLockKey).Error)
			go func() { moved <- db.Transaction(Hold) }()
			notYet("a move during a migration", moved)
			return conn.Exec("SELECT pg_advisory_unlock(?)", MigrationLockKey).Error
		}))
		must(t, <-moved)

		asked := make(chan error, 1)
		must(t, db.Transaction(func(tx *gorm.DB) error {
			if err := Hold(tx); err != nil {
				return err
			}
			go func() {
				has, err := Any(db)
				if err == nil && has {
					err = errors.New("someone is here, with the table gone and no workspace")
				}
				asked <- err
			}()
			notYet("whether anyone is here, during a move", asked)
			return tx.Migrator().DropTable(&model.User{})
		}))
		must(t, <-asked)

		// Each lock that cannot be taken stops the move and the question.
		must(t, db.AutoMigrate(&model.User{}))
		var failing string
		if err := db.Callback().Raw().Before("gorm:raw").Register("test:lock", func(tx *gorm.DB) {
			if failing != "" && strings.HasPrefix(tx.Statement.SQL.String(), failing) {
				_ = tx.AddError(errBoom)
			}
		}); err != nil {
			t.Fatal(err)
		}
		for _, failing = range []string{"SELECT pg_advisory_xact_lock(", "LOCK TABLE"} {
			if err := db.Transaction(Hold); !errors.Is(err, errBoom) {
				t.Errorf("with no %s: %v", failing, err)
			}
		}
		if err := db.Callback().Row().Before("gorm:row").Register("test:look", func(tx *gorm.DB) {
			if failing != "" && strings.HasPrefix(tx.Statement.SQL.String(), failing) {
				_ = tx.AddError(errBoom)
			}
		}); err != nil {
			t.Fatal(err)
		}
		for _, failing = range []string{"SELECT pg_advisory_xact_lock_shared(", "SELECT count(*) FROM information_schema"} {
			if _, err := Any(db); !errors.Is(err, errBoom) {
				t.Errorf("Any with no %s: %v", failing, err)
			}
		}
	})
}

// Asking whether anyone is here only reads, so a write under way does not hold
// it up.
func TestAnyBesideAWrite(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		must(t, db.AutoMigrate(&model.User{}, &model.Workspace{}, &model.MergedWorkspace{}))
		must(t, db.Transaction(func(tx *gorm.DB) error {
			if err := oldRow(tx, addon.Account{ID: 5, Email: "ada@example.com"}); err != nil {
				return err
			}
			started := time.Now()
			has, err := Any(db)
			if err != nil || has || time.Since(started) > 2*time.Second {
				t.Errorf("anyone here = %v, %v after %v", has, err, time.Since(started))
			}
			return nil
		}))
	})
}

// A move that another session keeps waiting gives up, says so and names the
// query that finds the session, and waits no longer on one that does not.
func TestHoldGivesUp(t *testing.T) {
	eachDB(t, func(t *testing.T, db *gorm.DB) {
		if db.Name() != "postgres" {
			t.Skip("SQLite's writer waits as long as its busy timeout")
		}
		must(t, db.AutoMigrate(&model.User{}, &model.AccountDeletion{}))
		was := holdWait
		holdWait = 300 * time.Millisecond
		t.Cleanup(func() { holdWait = was })
		givesUp := func(what string) {
			t.Helper()
			err := db.Transaction(Hold)
			if !errors.Is(err, ErrHeld) || !strings.Contains(err.Error(), "pg_stat_activity") {
				t.Errorf("behind %s: %v", what, err)
			}
			var holders []struct{ PID int }
			if err := db.Raw(HeldBy).Scan(&holders).Error; err != nil || len(holders) == 0 {
				t.Errorf("behind %s, who holds it: %v, %v", what, holders, err)
			}
		}
		// As pg_dump has it.
		must(t, db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Exec("LOCK TABLE users IN ACCESS SHARE MODE").Error; err != nil {
				return err
			}
			givesUp("a dump")
			return nil
		}))
		must(t, db.Connection(func(pinned *gorm.DB) error {
			conn := pinned.Session(&gorm.Session{NewDB: true})
			must(t, conn.Exec("SELECT pg_advisory_lock(?)", MigrationLockKey).Error)
			givesUp("a migration")
			return conn.Exec("SELECT pg_advisory_unlock(?)", MigrationLockKey).Error
		}))
		must(t, db.Transaction(func(tx *gorm.DB) error {
			must(t, tx.Exec("SET LOCAL lock_timeout = '7s'").Error)
			must(t, Hold(tx))
			var after string
			must(t, tx.Raw("SELECT current_setting('lock_timeout')").Scan(&after).Error)
			if after != "7s" {
				t.Errorf("the transaction waits %s after Hold, want 7s", after)
			}
			return nil
		}))

		// The wait that cannot be read, set or put back stops the move.
		var failing string
		var at, seen int
		fail := func(tx *gorm.DB) {
			if failing != "" && strings.HasPrefix(tx.Statement.SQL.String(), failing) {
				if seen++; seen == at {
					_ = tx.AddError(errBoom)
				}
			}
		}
		for _, err := range []error{
			db.Callback().Raw().Before("gorm:raw").Register("test:wait", fail),
			db.Callback().Row().Before("gorm:row").Register("test:read", fail),
		} {
			must(t, err)
		}
		for _, c := range []struct {
			sql string
			at  int
		}{
			{"SELECT current_setting", 1}, {"SELECT set_config", 1}, {"SELECT set_config", 2},
			{"SELECT pg_advisory_xact_lock", 2}, {"SELECT count(*) FROM information_schema", 1},
		} {
			failing, at, seen = c.sql, c.at, 0
			if err := db.Transaction(Hold); !errors.Is(err, errBoom) || errors.Is(err, ErrHeld) {
				t.Errorf("with %q failing at %d: %v", c.sql, c.at, err)
			}
		}
	})
}

// A mover that cannot record who was deleted does not go on: the table it
// takes away is the only place that says.
func TestHoldFailsWithItsRecord(t *testing.T) {
	db := emptySQLite(t)
	must(t, db.AutoMigrate(&model.User{}, &model.ServerRegion{}))
	if err := db.Transaction(Hold); err == nil {
		t.Error("held with nowhere to record deletions")
	}
}

// A mover that cannot take SQLite's write lock does not go on.
func TestHoldWithNoTable(t *testing.T) {
	db := emptySQLite(t)
	if err := db.Transaction(Hold); err == nil {
		t.Error("held with nothing to write")
	}
}
