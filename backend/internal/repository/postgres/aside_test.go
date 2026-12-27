// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package postgres

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// onDSN is a database whose dialector is Postgres at dsn, not connected.
func onDSN(dsn string) *repository {
	return &repository{db: &gorm.DB{Config: &gorm.Config{Dialector: postgres.New(postgres.Config{DSN: dsn})}}}
}

// Aside opens a second pool to the same database, of the size asked for.
func TestAsideOpensAPoolOfItsOwn(t *testing.T) {
	fakeDB(t, 0)
	var dialed string
	open := openDB
	openDB = func(dsn string) (*gorm.DB, error) { dialed = dsn; return open(dsn) }

	aside, err := Aside(onDSN("host=db"), 3)
	if err != nil {
		t.Fatal(err)
	}
	defer aside.Close(context.Background())
	pool, err := aside.Conn(context.Background()).DB()
	if err != nil {
		t.Fatal(err)
	}
	if got := pool.Stats().MaxOpenConnections; dialed != "host=db" || got != 3 {
		t.Errorf("dialed %q with a pool of %d, want host=db and 3", dialed, got)
	}
}

// A database with no DSN to open again is answered as it is, and closing
// the answer leaves it open.
func TestAsideOfAnotherDatabaseIsItself(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	for name, of := range map[string]*repository{"sqlite": {db: db}, "no DSN": onDSN("")} {
		attempts, _ := fakeDB(t, 0)
		aside, err := Aside(of, 3)
		if err != nil {
			t.Fatal(err)
		}
		aside.Close(context.Background())
		if *attempts != 0 || aside.Conn(context.Background()) != of.db {
			t.Errorf("%s: another database was opened", name)
		}
	}
	if err := pool.Ping(); err != nil {
		t.Errorf("closing the answer closed the database: %v", err)
	}
}

func TestAsideReportsADatabaseItCannotOpen(t *testing.T) {
	fakeDB(t, connectAttempts)
	if _, err := Aside(onDSN("host=db"), 3); err == nil || !strings.Contains(err.Error(), "a second pool") {
		t.Errorf("Aside = %v, want the second pool refused", err)
	}

	openDB = func(string) (*gorm.DB, error) { return noHandleDB(t), nil }
	if _, err := Aside(onDSN("host=db"), 3); err == nil || errors.Is(err, ErrDisabled) || !strings.Contains(err.Error(), "failed to get database connection") {
		t.Errorf("Aside = %v, want a database handle error", err)
	}
}
