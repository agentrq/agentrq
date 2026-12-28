// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addontest

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func openDB(t *testing.T, d gorm.Dialector) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(d, &gorm.Config{Logger: logger.Discard})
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

func sqliteDB(t *testing.T) *gorm.DB {
	t.Helper()
	return openDB(t, sqlite.Open("file:"+filepath.Join(t.TempDir(), "a.db")+"?_pragma=busy_timeout(5000)"))
}

// postgresDB is a new database, or nil with no Postgres to test on.
func postgresDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("AGENTRQ_TEST_POSTGRES_DSN")
	if dsn == "" {
		return nil
	}
	admin := openDB(t, postgres.Open(dsn))
	name := fmt.Sprintf("addontest_%d", time.Now().UnixNano())
	if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Exec("DROP DATABASE " + name + " WITH (FORCE)") })
	return openDB(t, postgres.Open(dsn+" dbname="+name))
}

// told is a test that keeps what it is told, for a check that should fail.
type told struct {
	testing.TB
	failures []string
}

func (r *told) Helper()                   {}
func (r *told) Error(args ...any)         { r.failures = append(r.failures, fmt.Sprint(args...)) }
func (r *told) Errorf(f string, a ...any) { r.failures = append(r.failures, fmt.Sprintf(f, a...)) }
func (r *told) Fatalf(f string, a ...any) { r.Errorf(f, a...); runtime.Goexit() }

// check runs CheckAccounts on s, and answers what it says against it.
func check(t *testing.T, db *gorm.DB, s addon.Accounts) string {
	t.Helper()
	if err := db.Migrator().DropTable(AccountsTable); err != nil {
		t.Fatal(err)
	}
	if err := (Accounts{}).Migrate(db); err != nil {
		t.Fatal(err)
	}
	r, done := &told{TB: t}, make(chan struct{})
	go func() {
		defer close(done)
		CheckAccounts(r, db, s)
	}()
	<-done
	return strings.Join(r.failures, "\n")
}

type (
	countsDeleted struct{ Accounts }
	insertsAnyway struct{ Accounts }
	replaces      struct{ Accounts }
	loses         struct{ Accounts }
	neverLocks    struct{ Accounts }
	outsideTheTx  struct {
		Accounts
		db *gorm.DB
	}
	anyCase        struct{ Accounts }
	forgetsCleared struct{ Accounts }
	onlyIDs        struct{ Accounts }
	listsDeleted   struct{ Accounts }
)

func (onlyIDs) DeletedSince(db *gorm.DB, since time.Time) ([]addon.Account, error) {
	as, err := Accounts{}.DeletedSince(db, since)
	for i := range as {
		as[i] = addon.Account{ID: as[i].ID}
	}
	return as, err
}

func (listsDeleted) IDs(db *gorm.DB, after int64, limit int) ([]int64, error) {
	var ids []int64
	return ids, db.Model(&accountRow{}).Where("id > ?", after).Order("id").Limit(limit).Pluck("id", &ids).Error
}

func (countsDeleted) Count(db *gorm.DB) (int64, error) {
	var n int64
	return n, db.Model(&accountRow{}).Count(&n).Error
}

func (insertsAnyway) UpdateProfile(tx *gorm.DB, a addon.Account) error {
	row := accountRow(a)
	return tx.Save(&row).Error
}

func (replaces) Create(tx *gorm.DB, a addon.Account) error {
	if err := tx.Where("id = ? OR email = ?", a.ID, a.Email).Delete(&accountRow{}).Error; err != nil {
		return err
	}
	return Accounts{}.Create(tx, a)
}

func (loses) Create(*gorm.DB, addon.Account) error { return errors.New("disk full") }

func (neverLocks) Lock(tx *gorm.DB, id int64) error {
	var row accountRow
	return found(tx.Where("id = ?", id).Limit(1).Find(&row))
}

func (s outsideTheTx) Create(_ *gorm.DB, a addon.Account) error { return Accounts{}.Create(s.db, a) }

func (anyCase) ByEmail(db *gorm.DB, email string) (addon.Account, error) {
	return Accounts{}.ByEmailFold(db, email)
}

func (forgetsCleared) MarkCleared(tx *gorm.DB, a addon.Account) error {
	return found(deleted(tx).Where("id = ?", a.ID).UpdateColumn("email", a.Email))
}

// CheckAccounts passes a store that keeps to the interface, and says what is
// wrong with one that does not.
func TestCheckAccounts(t *testing.T) {
	db, pg := sqliteDB(t), postgresDB(t)
	if got := check(t, db, Accounts{}); got != "" {
		t.Errorf("a good store on SQLite: %s", got)
	}
	for name, tc := range map[string]struct {
		s    addon.Accounts
		want string
	}{
		"counts the deleted":           {countsDeleted{}, "Count beside a deleted account: 2"},
		"inserts what it cannot find":  {insertsAnyway{}, "UpdateProfile of no account"},
		"replaces a taken account":     {replaces{}, "Create took an id that is taken\nCreate took an address that is taken"},
		"cannot write":                 {loses{}, "Create: disk full"},
		"finds an address in any case": {anyCase{}, "ByEmail in another case"},
		"forgets when it was cleared":  {forgetsCleared{}, "Deleted after MarkCleared"},
		"reads only the deleted's ids": {onlyIDs{}, "DeletedSince's account"},
		"lists the deleted":            {listsDeleted{}, "IDs beside deleted accounts"},
	} {
		if got := check(t, db, tc.s); !strings.Contains(got, tc.want) {
			t.Errorf("a store that %s: %q, want %q in it", name, got, tc.want)
		}
	}
	if pg == nil {
		return // SQLite's one writer hides the rest
	}
	if got := check(t, pg, Accounts{}); got != "" {
		t.Errorf("a good store on Postgres: %s", got)
	}
	if got := check(t, pg, neverLocks{}); !strings.Contains(got, "a second Lock did not wait") {
		t.Errorf("a store that never locks: %q", got)
	}
	if got := check(t, pg, outsideTheTx{db: pg}); !strings.Contains(got, "an account whose transaction was undone") {
		t.Errorf("a store that writes outside the change: %q", got)
	}
}

func TestMoveAccounts(t *testing.T) {
	db := sqliteDB(t)
	add := AccountsAddOn()
	if err := errors.Join(Migrate(db), db.AutoMigrate(&model.User{})); err != nil {
		t.Fatal(err)
	}
	host := addon.Host{DB: func(context.Context) *gorm.DB { return db }, LockAccounts: func(*gorm.DB) error { return nil }}
	if err := db.Exec("INSERT INTO users (id, email, name) VALUES (1, 'root@agentrq.local', 'Root'), (5, 'ada@example.com', 'Ada')").Error; err != nil {
		t.Fatal(err)
	}
	// Whatever fails, the accounts stay where they were.
	if _, err := add.Build(host); err == nil || !db.Migrator().HasTable(addon.AccountsTable) {
		t.Errorf("moved with no table to move to: %v", err)
	}
	if err := db.AutoMigrate(add.Models...); err != nil {
		t.Fatal(err)
	}
	busy := errors.New("busy")
	if err := MoveAccounts(db, func(*gorm.DB) error { return busy }); !errors.Is(err, busy) {
		t.Errorf("a lock that failed: %v", err)
	}
	for range 2 {
		parts, err := add.Build(host)
		if err != nil || parts.Accounts != (Accounts{}) || db.Migrator().HasTable(addon.AccountsTable) {
			t.Fatalf("building: %+v, %v", parts, err)
		}
	}
	if as, err := (Accounts{}).List(db, []int64{1, 5}); err != nil || len(as) != 1 || as[0].Name != "Ada" {
		t.Errorf("moved %+v, %v, want Ada alone", as, err)
	}
}

func TestAccountsPassOnAFailure(t *testing.T) {
	db := sqliteDB(t) // with no table
	_, get := Accounts{}.Get(db, 5)
	_, list := Accounts{}.List(db, []int64{5})
	for what, err := range map[string]error{"Get": get, "List": list, "Lock": Accounts{}.Lock(db, 5)} {
		if err == nil || errors.Is(err, addon.ErrNotFound) {
			t.Errorf("%s: %v, want the database's error", what, err)
		}
	}
}
