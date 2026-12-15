// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clusternotices

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/jackc/pgx/v5"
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

// freshDB is a new empty database on AGENTRQ_TEST_POSTGRES_DSN's server,
// dropped when the test ends, and its DSN; or a skip.
func freshDB(t *testing.T) (*gorm.DB, string) {
	t.Helper()
	server := os.Getenv("AGENTRQ_TEST_POSTGRES_DSN")
	if server == "" {
		t.Skip("AGENTRQ_TEST_POSTGRES_DSN is not set")
	}
	admin := open(t, postgres.Open(server))
	name := fmt.Sprintf("cluster_notices_%d", time.Now().UnixNano())
	if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
		t.Fatalf("create database: %v", err)
	}
	t.Cleanup(func() { admin.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)") })
	dsn := server + " dbname=" + name
	return open(t, postgres.Open(dsn)), dsn
}

// The listener's set-up is the table, then LISTEN on the channel, in one
// statement string; its text never changes.
func TestTheListenSetUpIsTheTableThenListen(t *testing.T) {
	want := "CREATE UNLOGGED TABLE IF NOT EXISTS cluster_notices (id bigserial PRIMARY KEY, body text NOT NULL, created_at timestamptz NOT NULL DEFAULT now()); LISTEN agentrq_cluster"
	if ListenSQL != want {
		t.Errorf("ListenSQL = %q", ListenSQL)
	}
}

// On a database that is no Postgres, every statement fails.
func TestEveryStatementFailsOffPostgres(t *testing.T) {
	r := New(gormConn{open(t, sqlite.Open("file::memory:"))})
	ctx := context.Background()
	if _, err := r.Insert(ctx, "x"); err == nil {
		t.Error("insert")
	}
	if _, err := r.Take(ctx, 1); err == nil {
		t.Error("take")
	}
	if _, err := r.Sweep(ctx, time.Minute); err == nil {
		t.Error("sweep")
	}
	if err := r.Notify(ctx, "x"); err == nil {
		t.Error("notify")
	}
}

// A body written is taken once; the sweep deletes only what is older than
// its age; a notification reaches a listener on the channel.
func TestPGNoticesAreWrittenTakenSweptAndNotified(t *testing.T) {
	db, dsn := freshDB(t)
	ctx := context.Background()
	listener, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close(context.Background()) })
	if _, err := listener.Exec(ctx, ListenSQL); err != nil {
		t.Fatal(err)
	}
	r := New(gormConn{db})

	row, err := r.Insert(ctx, "body")
	if err != nil || row == 0 {
		t.Fatalf("insert: %d, %v", row, err)
	}
	if body, err := r.Take(ctx, row); err != nil || body != "body" {
		t.Errorf("take: %q, %v", body, err)
	}
	if body, err := r.Take(ctx, row); err != nil || body != "" {
		t.Errorf("take again: %q, %v", body, err)
	}

	if err := db.Exec("INSERT INTO cluster_notices (body, created_at) VALUES ('old', now() - interval '10 minutes'), ('fresh', now())").Error; err != nil {
		t.Fatal(err)
	}
	if rows, err := r.Sweep(ctx, 5*time.Minute); err != nil || rows != 1 {
		t.Errorf("sweep: %d, %v", rows, err)
	}
	if rows, err := r.Sweep(ctx, 5*time.Minute); err != nil || rows != 0 {
		t.Errorf("sweep again: %d, %v", rows, err)
	}

	if err := r.Notify(ctx, "hello"); err != nil {
		t.Fatal(err)
	}
	wait, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	n, err := listener.WaitForNotification(wait)
	if err != nil || n.Channel != Channel || n.Payload != "hello" {
		t.Errorf("notification %+v, %v", n, err)
	}
}
