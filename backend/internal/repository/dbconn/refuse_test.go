// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package dbconn

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

type thing struct {
	ID   int64
	Name string
}

// refusable is a database holding one thing, which refuses while *lapsed.
func refusable(t *testing.T) (*gorm.DB, *bool) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: Logger})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1) // one :memory: database
	t.Cleanup(func() { _ = pool.Close() })
	if err := db.AutoMigrate(&thing{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&thing{ID: 1, Name: "kept"}).Error; err != nil {
		t.Fatal(err)
	}
	lapsed := false
	if err := Refuse(db, func() bool { return lapsed }); err != nil {
		t.Fatal(err)
	}
	return db, &lapsed
}

// Every way a statement is made through GORM is refused while refused says
// so, in a transaction too, and none of it reaches the database; before and
// after, each runs.
func TestRefuseEveryStatement(t *testing.T) {
	var n int
	var rows []thing
	statements := map[string]func(db *gorm.DB) error{
		"create": func(db *gorm.DB) error { return db.Create(&thing{Name: "new"}).Error },
		"query":  func(db *gorm.DB) error { return db.Find(&rows).Error },
		"update": func(db *gorm.DB) error { return db.Model(&thing{ID: 1}).Update("name", "changed").Error },
		"delete": func(db *gorm.DB) error { return db.Delete(&thing{ID: 1}).Error },
		"raw":    func(db *gorm.DB) error { return db.Exec("UPDATE things SET name = ?", "changed").Error },
		"scan":   func(db *gorm.DB) error { return db.Raw("SELECT count(*) FROM things").Scan(&n).Error },
		"transaction": func(db *gorm.DB) error {
			return db.Transaction(func(tx *gorm.DB) error { return tx.Create(&thing{Name: "new"}).Error })
		},
		"session": func(db *gorm.DB) error {
			return db.Session(&gorm.Session{NewDB: true}).WithContext(context.Background()).First(&thing{}).Error
		},
	}
	for name, run := range statements {
		t.Run(name, func(t *testing.T) {
			db, lapsed := refusable(t)
			*lapsed = true
			if err := run(db); !errors.Is(err, ErrRefused) {
				t.Errorf("lapsed: %v", err)
			}
			*lapsed = false
			var got []thing
			if err := db.Find(&got).Error; err != nil || len(got) != 1 || got[0].Name != "kept" {
				t.Errorf("after the refusal: %+v, %v", got, err)
			}
			if err := run(db); err != nil {
				t.Errorf("held: %v", err)
			}
		})
	}
}

// Row hands its caller a row to Scan even when refused: nil would panic.
func TestRefuseRow(t *testing.T) {
	db, lapsed := refusable(t)
	*lapsed = true
	var n int
	if err := db.Raw("SELECT count(*) FROM things").Row().Scan(&n); !errors.Is(err, context.Canceled) || n != 0 {
		t.Errorf("lapsed: %d, %v", n, err)
	}
	*lapsed = false
	if err := db.Raw("SELECT count(*) FROM things").Row().Scan(&n); err != nil || n != 1 {
		t.Errorf("held: %d, %v", n, err)
	}
}

// The pool itself is not covered, nor is a statement built and never sent,
// as a subquery is.
func TestRefuseLeavesThePoolAndDryRuns(t *testing.T) {
	db, lapsed := refusable(t)
	*lapsed = true
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.ExecContext(context.Background(), "UPDATE things SET name = 'kept'"); err != nil {
		t.Errorf("pool: %v", err)
	}
	if err := pool.PingContext(context.Background()); err != nil {
		t.Errorf("ping: %v", err)
	}
	if err := db.Session(&gorm.Session{DryRun: true}).Find(&[]thing{}).Error; err != nil {
		t.Errorf("dry run: %v", err)
	}
}

// A callback that cannot be ordered is an error, not a database left open.
func TestRefuseFailingToRegister(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: Logger.LogMode(1)})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Callback().Create().Before(refuseCallback).After(refuseCallback).Register("test:probe", func(*gorm.DB) {}); err != nil {
		t.Fatal(err)
	}
	if err := Refuse(db, func() bool { return false }); err == nil {
		t.Error("registered")
	}
}

// A refused statement is not logged: the lapse is, once, by the lease.
func TestLoggerSkipsRefused(t *testing.T) {
	buf := captureLog(t)
	Logger.Trace(context.Background(), time.Now(), query, ErrRefused)
	if buf.Len() != 0 {
		t.Errorf("logged %q", buf.String())
	}
}
