// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package closedmarks

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// gormConn is a DBConn on one *gorm.DB.
type gormConn struct{ db *gorm.DB }

func (c gormConn) Conn(context.Context) *gorm.DB { return c.db }
func (c gormConn) Close(context.Context)         {}

func open(t *testing.T, dialector gorm.Dialector) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(dialector, &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

// sqliteDB is a migrated SQLite database in a file of its own.
func sqliteDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := open(t, sqlite.Open(filepath.Join(t.TempDir(), "claims.db")+"?_pragma=busy_timeout(5000)"))
	if err := db.AutoMigrate(&model.ClosedAccountsMark{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// postgresDB is a new migrated database on AGENTRQ_TEST_POSTGRES_DSN's
// server, dropped when the test ends; or a skip.
func postgresDB(t *testing.T) *gorm.DB {
	t.Helper()
	server := os.Getenv("AGENTRQ_TEST_POSTGRES_DSN")
	if server == "" {
		t.Skip("AGENTRQ_TEST_POSTGRES_DSN is not set")
	}
	admin := open(t, postgres.Open(server))
	name := fmt.Sprintf("closed_marks_%d", time.Now().UnixNano())
	if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
		t.Fatalf("create database: %v", err)
	}
	t.Cleanup(func() { admin.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)") })
	db := open(t, postgres.Open(server+" dbname="+name))
	if err := db.AutoMigrate(&model.ClosedAccountsMark{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// onBoth runs test on SQLite, and on Postgres when the server is set.
func onBoth(t *testing.T, test func(t *testing.T, db *gorm.DB)) {
	t.Run("sqlite", func(t *testing.T) { test(t, sqliteDB(t)) })
	t.Run("postgres", func(t *testing.T) { test(t, postgresDB(t)) })
}

// The mark is 0 until it is set, then what was set last, on every pool.
func TestTheMarkIsWhatWasSetLast(t *testing.T) {
	onBoth(t, func(t *testing.T, db *gorm.DB) {
		ctx := context.Background()
		here, there := New(gormConn{db}), New(gormConn{open(t, db.Dialector)})
		if got, err := here.Read(ctx); got != 0 || err != nil {
			t.Fatalf("never set: %d, %v", got, err)
		}
		for _, mark := range []int64{7, 9} {
			if err := here.Set(ctx, mark); err != nil {
				t.Fatal(err)
			}
			if got, err := there.Read(ctx); got != mark || err != nil {
				t.Errorf("read %d, %v, want %d", got, err, mark)
			}
		}
		var rows int64
		if err := db.Model(&model.ClosedAccountsMark{}).Count(&rows).Error; err != nil || rows != 1 {
			t.Errorf("%d rows, %v", rows, err)
		}
		canceled, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := here.Read(canceled); err == nil {
			t.Error("a read that failed answered no error")
		}
		if err := here.Set(canceled, 1); err == nil {
			t.Error("a write that failed answered no error")
		}
	})
}
