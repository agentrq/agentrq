// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package dbconn

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/agentrq/agentrq/backend/internal/data/dataerr"
	"github.com/agentrq/agentrq/backend/internal/data/writepass"
)

type gateOf struct{ err error }

func (g gateOf) Allow(ctx context.Context) (bool, func(), error) {
	return writepass.Admin(ctx), func() {}, g.err
}

// counting lets every write go, and counts those that are not over.
type counting struct{ open, all int }

func (c *counting) Allow(context.Context) (bool, func(), error) {
	c.open, c.all = c.open+1, c.all+1
	return false, sync.OnceFunc(func() { c.open-- }), nil
}

// A write let go says when it is over, however it ends.
func TestEveryWriteSaysWhenItIsOver(t *testing.T) {
	c := &counting{}
	db := guardedFile(t, c)
	for _, fail := range []error{nil, errors.New("rolled back")} {
		if err := db.Transaction(func(tx *gorm.DB) error {
			if c.open != 1 {
				t.Errorf("%d open in a transaction", c.open)
			}
			return fail
		}); !errors.Is(err, fail) {
			t.Error(err)
		}
	}
	if _, err := db.ConnPool.ExecContext(t.Context(), "INSERT INTO notes VALUES (1)"); err != nil {
		t.Error(err)
	}
	rows, err := db.ConnPool.QueryContext(t.Context(), "INSERT INTO notes VALUES (1) RETURNING id")
	if err != nil {
		t.Fatal(err)
	}
	_ = rows.Close()
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	if err := db.WithContext(gone).Transaction(func(*gorm.DB) error { return nil }); err == nil {
		t.Error("a transaction of a caller that left")
	}
	if c.open != 0 || c.all != 5 {
		t.Errorf("%d of %d still open", c.open, c.all)
	}
}

func guardedFile(t *testing.T, gate Gate) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+filepath.Join(t.TempDir(), "g.db")), &gorm.Config{Logger: logger.Discard, TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if pool, err := db.DB(); err == nil {
			_ = pool.Close()
		}
	})
	if err := db.Exec("CREATE TABLE notes (id integer)").Error; err != nil {
		t.Fatal(err)
	}
	if err := SetGate(db, gate); err != nil {
		t.Fatal(err)
	}
	return db
}

// Whatever its form, a write asks the gate, and a read does not.
func TestEveryFormOfAWriteAsksTheGate(t *testing.T) {
	db := guardedFile(t, gateOf{dataerr.ErrMaintenance})
	ctx := t.Context()
	pool := db.ConnPool
	if _, err := pool.ExecContext(ctx, "INSERT INTO notes VALUES (1)"); !errors.Is(err, dataerr.ErrMaintenance) {
		t.Errorf("exec: %v", err)
	}
	if _, err := pool.ExecContext(writepass.WithAdmin(ctx), "INSERT INTO notes VALUES (1)"); !errors.Is(err, dataerr.ErrMaintenance) {
		t.Errorf("an admin's, where the gate is shut to it: %v", err)
	}
	if _, err := pool.QueryContext(ctx, "WITH n AS (SELECT 1) INSERT INTO notes SELECT * FROM n RETURNING id"); !errors.Is(err, dataerr.ErrMaintenance) {
		t.Errorf("query: %v", err)
	}
	if err := db.Transaction(func(*gorm.DB) error { return nil }); !errors.Is(err, dataerr.ErrMaintenance) {
		t.Errorf("transaction: %v", err)
	}
	for _, read := range []string{"SELECT * FROM notes", "WITH n AS (SELECT 1) SELECT * FROM n", ""} {
		rows, err := pool.QueryContext(ctx, read)
		if err != nil {
			t.Errorf("%q: %v", read, err)
			continue
		}
		_ = rows.Close()
	}
	if _, err := pool.ExecContext(ctx, ""); err != nil {
		t.Errorf("an empty statement: %v", err)
	}
}

// An admin's write is not half done: with no pass given, taken back or
// refused by the database, nothing of it stays.
func TestAnAdminsPassThatFails(t *testing.T) {
	admin := writepass.WithAdmin(context.Background())
	const insert = "INSERT INTO notes VALUES (1)"
	for name, tc := range map[string]struct {
		before []string
		write  string
	}{
		"given":      {[]string{"CREATE TABLE " + PassTable + " (other integer)"}, insert},
		"taken back": {[]string{"CREATE TABLE " + PassTable + " (id integer)", "CREATE TRIGGER t BEFORE DELETE ON " + PassTable + " BEGIN SELECT RAISE(ABORT, 'no'); END"}, insert},
		"refused":    {nil, "INSERT INTO notes VALUES (1, 2, 3)"},
	} {
		t.Run(name, func(t *testing.T) {
			db := guardedFile(t, gateOf{})
			for _, s := range tc.before {
				if err := db.Exec(s).Error; err != nil {
					t.Fatal(err)
				}
			}
			if _, err := db.ConnPool.ExecContext(admin, tc.write); err == nil {
				t.Error("it passed for done")
			}
			var n int64
			if err := db.Table("notes").Count(&n).Error; err != nil || n != 0 {
				t.Errorf("%d rows stay, %v", n, err)
			}
		})
	}
}

func TestADatabaseThatIsGone(t *testing.T) {
	db := guardedFile(t, gateOf{})
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	_ = pool.Close()
	if err := db.Transaction(func(*gorm.DB) error { return nil }); err == nil {
		t.Error("a transaction began")
	}
	if err := errors.Join(Guard(&gorm.DB{Config: &gorm.Config{}}), SetGate(&gorm.DB{Config: &gorm.Config{}}, nil)); err == nil {
		t.Error("no database was guarded")
	}
}

// untranslated is a dialect that names no errors.
type untranslated struct{ gorm.Dialector }

func TestADialectThatNamesNoErrors(t *testing.T) {
	other := errors.New("other")
	d := dialect{Dialector: untranslated{}}
	if err := d.Translate(other); err != other {
		t.Errorf("got %v", err)
	}
	if got := Dialector(&gorm.DB{Config: &gorm.Config{Dialector: untranslated{}}}); got != (untranslated{}) {
		t.Errorf("got %v", got)
	}
}
