// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamlive

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/mustafaturan/monoflake"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teamrepo"
	"github.com/agentrq/agentrq/backend/addons/teams/teamtest"
)

// pages are the users' open pages, as a host's Live, Listening and
// AnyListening see them: a user listens once open, and what Live sends a
// user who listens is kept for them until it is taken. One sent to a user
// who does not is dropped, as the server drops it.
type pages struct {
	open map[int64]bool
	sent map[int64][]addon.LiveEvent
}

func newPages() *pages { return &pages{open: map[int64]bool{}, sent: map[int64][]addon.LiveEvent{}} }

// opens opens a page of each user.
func (p *pages) opens(userIDs ...int64) {
	for _, id := range userIDs {
		p.open[id] = true
	}
}

// live is the host's Live over p, its LiveTask liveTask.
func (p *pages) live(liveTask func(ctx context.Context, e addon.Event) (addon.LiveTask, error)) Live {
	return Live{
		Live: func(userID int64, e addon.LiveEvent) {
			if p.open[userID] {
				p.sent[userID] = append(p.sent[userID], e)
			}
		},
		Listening:    func(userID int64) bool { return p.open[userID] },
		AnyListening: func() bool { return len(p.open) > 0 },
		LiveTask:     liveTask,
	}
}

// fixedTask is a LiveTask answering lt and err, counting its reads.
func fixedTask(lt addon.LiveTask, err error, reads *int) func(context.Context, addon.Event) (addon.LiveTask, error) {
	return func(context.Context, addon.Event) (addon.LiveTask, error) {
		*reads++
		return lt, err
	}
}

// streamEvent is one event a page was sent, its payload as its JSON reads.
type streamEvent struct {
	Type    string
	TeamID  string
	Payload map[string]any
}

// drain takes every event sent to userID's pages.
func (p *pages) drain(t *testing.T, userID int64) []streamEvent {
	t.Helper()
	var out []streamEvent
	for _, e := range p.sent[userID] {
		b, err := json.Marshal(e.Payload)
		if err != nil {
			t.Fatal(err)
		}
		se := streamEvent{Type: e.Type}
		if e.Scope != 0 {
			se.TeamID = monoflake.ID(e.Scope).String()
		}
		if err := json.Unmarshal(b, &se.Payload); err != nil {
			t.Fatal(err)
		}
		out = append(out, se)
	}
	delete(p.sent, userID)
	return out
}

// kinds is the events as "type@team", sorted.
func kinds(es []streamEvent) string {
	out := make([]string, len(es))
	for i, e := range es {
		out[i] = e.Type + "@" + e.TeamID
	}
	sort.Strings(out)
	return strings.Join(out, " ")
}

// teamStreamDBs is a SQLite file, and a fresh Postgres database when
// AGENTRQ_TEST_POSTGRES_DSN is set, each with the server's tables and
// Teams', as the server migrates them.
func teamStreamDBs(t *testing.T) map[string]*gorm.DB {
	t.Helper()
	dbs := map[string]*gorm.DB{"sqlite": openDB(t, sqlite.Open("file:"+filepath.Join(t.TempDir(), "a.db")+"?_pragma=busy_timeout(5000)"))}
	if dsn := os.Getenv("AGENTRQ_TEST_POSTGRES_DSN"); dsn != "" {
		dbs["postgres"] = openDB(t, postgres.Open(freshPostgres(t, dsn)))
	}
	for _, db := range dbs {
		if err := teamtest.Migrate(db); err != nil {
			t.Fatal(err)
		}
	}
	return dbs
}

func openDB(t *testing.T, d gorm.Dialector) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(d, &gorm.Config{TranslateError: true, Logger: logger.Discard})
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

// freshPostgres is an empty database on dsn's server, dropped when the
// test ends.
func freshPostgres(t *testing.T, dsn string) string {
	t.Helper()
	admin := openDB(t, postgres.Open(dsn))
	name := fmt.Sprintf("teamlive_%d", time.Now().UnixNano())
	if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
		t.Fatalf("create database: %v", err)
	}
	t.Cleanup(func() { admin.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)") })
	return dsn + " dbname=" + name
}

// store is the team rows' store over db. The fan-out only reads, so it
// needs no lock and no hooks.
func store(db *gorm.DB) *teamrepo.Repo {
	return teamrepo.New(func(ctx context.Context) *gorm.DB { return db.WithContext(ctx) }, teamrepo.Deps{})
}

// userRow and workspaceRow are the server's accounts and workspaces, as
// far as the fan-out reads them.
type userRow struct {
	ID          int64
	Name, Email string
}

func (userRow) TableName() string { return "users" }

type workspaceRow struct {
	ID, UserID, ForkOfID int64
	Name                 string
	ArchivedAt           *time.Time
}

func (workspaceRow) TableName() string { return "workspaces" }
