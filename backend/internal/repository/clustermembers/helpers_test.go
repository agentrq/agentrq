// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clustermembers

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const errFlaky err = "flaky: refused"

// flakyPool is a pool whose calls fail on demand.
type flakyPool struct {
	*sql.DB
	failExec, failQuery, failBegin, failConn atomic.Bool
}

func (f *flakyPool) ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error) {
	if f.failExec.Load() {
		return nil, errFlaky
	}
	return f.DB.ExecContext(ctx, q, args...)
}

func (f *flakyPool) QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row {
	if f.failQuery.Load() {
		done, cancel := context.WithCancel(ctx)
		cancel()
		return f.DB.QueryRowContext(done, q, args...)
	}
	return f.DB.QueryRowContext(ctx, q, args...)
}

func (f *flakyPool) BeginTx(ctx context.Context, opts *sql.TxOptions) (*sql.Tx, error) {
	if f.failBegin.Load() {
		return nil, errFlaky
	}
	return f.DB.BeginTx(ctx, opts)
}

func (f *flakyPool) Conn(ctx context.Context) (*sql.Conn, error) {
	if f.failConn.Load() {
		return nil, errFlaky
	}
	return f.DB.Conn(ctx)
}

func openPG(t *testing.T, dsn string) *sql.DB {
	t.Helper()
	conn, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	db, err := conn.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// freshPostgres is an empty database on AGENTRQ_TEST_POSTGRES_DSN's server,
// or a skip.
func freshPostgres(t *testing.T) string {
	t.Helper()
	server := os.Getenv("AGENTRQ_TEST_POSTGRES_DSN")
	if server == "" {
		t.Skip("AGENTRQ_TEST_POSTGRES_DSN is not set")
	}
	admin := openPG(t, server)
	name := fmt.Sprintf("cluster_members_%d", time.Now().UnixNano())
	if _, err := admin.Exec("CREATE DATABASE " + name); err != nil {
		t.Fatalf("create database: %v", err)
	}
	t.Cleanup(func() { _, _ = admin.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)") })
	return server + " dbname=" + name
}

// migrated is a fresh database with the tables, and a pool of its own on it.
func migrated(t *testing.T) (*flakyPool, Repository) {
	t.Helper()
	pool := &flakyPool{DB: openPG(t, freshPostgres(t))}
	r := New(pool)
	if err := r.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	return pool, r
}

func exec(t *testing.T, db *sql.DB, q string) {
	t.Helper()
	if _, err := db.Exec(q); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

// lockHolders are the sessions holding the members lock.
func lockHolders(t *testing.T, db *sql.DB) []int {
	t.Helper()
	key := membersLockKey
	rows, err := db.Query(`SELECT pid FROM pg_locks WHERE locktype = 'advisory' AND granted
AND database = (SELECT oid FROM pg_database WHERE datname = current_database())
AND classid = $1 AND objid = $2 AND objsubid = 1`, int64(uint32(key>>32)), int64(uint32(key)))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var pids []int
	for rows.Next() {
		var pid int
		if err := rows.Scan(&pid); err != nil {
			t.Fatal(err)
		}
		pids = append(pids, pid)
	}
	return pids
}

func waitFor(t *testing.T, within time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(within)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("not within %s: %s", within, what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
