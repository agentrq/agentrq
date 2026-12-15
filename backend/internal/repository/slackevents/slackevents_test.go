// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package slackevents

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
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
	if err := db.AutoMigrate(&model.SlackEventClaim{}); err != nil {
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
	name := fmt.Sprintf("slack_event_claims_%d", time.Now().UnixNano())
	if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
		t.Fatalf("create database: %v", err)
	}
	t.Cleanup(func() { admin.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)") })
	db := open(t, postgres.Open(server+" dbname="+name))
	if err := db.AutoMigrate(&model.SlackEventClaim{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// onBoth runs test on SQLite, and on Postgres when the server is set.
func onBoth(t *testing.T, test func(t *testing.T, db *gorm.DB)) {
	t.Run("sqlite", func(t *testing.T) { test(t, sqliteDB(t)) })
	t.Run("postgres", func(t *testing.T) { test(t, postgresDB(t)) })
}

func TestSlackEventsAClaimIsWonOnce(t *testing.T) {
	onBoth(t, func(t *testing.T, db *gorm.DB) {
		r, ctx := New(gormConn{db}), context.Background()
		at := time.Now()
		for i, want := range []bool{true, false, false} {
			got, err := r.Claim(ctx, model.SlackEventClaim{EventID: "Ev1", ClaimedAt: at})
			if err != nil || got != want {
				t.Fatalf("claim %d = %v, %v; want %v", i, got, err, want)
			}
		}
		if got, err := r.Claim(ctx, model.SlackEventClaim{EventID: "Ev2", ClaimedAt: at}); err != nil || !got {
			t.Fatalf("another event's claim = %v, %v", got, err)
		}
	})
}

// reopen is a second connection pool on db's database, as another
// instance has.
func reopen(t *testing.T, db *gorm.DB) *gorm.DB {
	t.Helper()
	return open(t, db.Dialector)
}

// Deliveries of one event racing on two connection pools, as on two
// instances: exactly one wins.
func TestSlackEventsConcurrentClaimsHaveOneWinner(t *testing.T) {
	onBoth(t, func(t *testing.T, db *gorm.DB) {
		instances := []Repository{New(gormConn{db}), New(gormConn{reopen(t, db)})}
		const racers = 16
		var wg sync.WaitGroup
		wins := make(chan bool, racers)
		start := make(chan struct{})
		for i := range racers {
			r := instances[i%2]
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				won, err := r.Claim(context.Background(), model.SlackEventClaim{EventID: "EvRace", ClaimedAt: time.Now()})
				if err != nil {
					t.Errorf("claim: %v", err)
				}
				wins <- won
			}()
		}
		close(start)
		wg.Wait()
		close(wins)
		n := 0
		for won := range wins {
			if won {
				n++
			}
		}
		if n != 1 {
			t.Fatalf("%d claims won, want 1", n)
		}
	})
}

func TestSlackEventsSweepDeletesOnlyOldClaims(t *testing.T) {
	onBoth(t, func(t *testing.T, db *gorm.DB) {
		r, ctx := New(gormConn{db}), context.Background()
		now := time.Now()
		for id, at := range map[string]time.Time{"EvOld": now.Add(-2 * time.Hour), "EvOlder": now.Add(-3 * time.Hour), "EvNew": now} {
			if _, err := r.Claim(ctx, model.SlackEventClaim{EventID: id, ClaimedAt: at}); err != nil {
				t.Fatal(err)
			}
		}
		n, err := r.Sweep(ctx, now.Add(-time.Hour))
		if err != nil || n != 2 {
			t.Fatalf("sweep = %d, %v; want 2", n, err)
		}
		// A swept event can be claimed again; a kept one cannot.
		if won, _ := r.Claim(ctx, model.SlackEventClaim{EventID: "EvOld", ClaimedAt: now}); !won {
			t.Error("a swept claim still holds")
		}
		if won, _ := r.Claim(ctx, model.SlackEventClaim{EventID: "EvNew", ClaimedAt: now}); won {
			t.Error("a kept claim was swept")
		}
	})
}

func TestSlackEventsFailWithoutTheTable(t *testing.T) {
	r, ctx := New(gormConn{open(t, sqlite.Open("file::memory:"))}), context.Background()
	if won, err := r.Claim(ctx, model.SlackEventClaim{EventID: "Ev1", ClaimedAt: time.Now()}); err == nil || won {
		t.Errorf("claim = %v, %v; want an error", won, err)
	}
	if _, err := r.Sweep(ctx, time.Now()); err == nil {
		t.Error("sweep: want an error")
	}
}
