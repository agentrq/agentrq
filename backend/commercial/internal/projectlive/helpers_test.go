// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectlive

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectmodel"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectrepo"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type sqliteConn struct{ db *gorm.DB }

func (c sqliteConn) Conn(context.Context) *gorm.DB { return c.db }
func (c sqliteConn) Close(context.Context)         {}

// freshPostgres is an empty database on AGENTRQ_TEST_POSTGRES_DSN's server,
// dropped when the test ends.
func freshPostgres(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("AGENTRQ_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("AGENTRQ_TEST_POSTGRES_DSN is not set")
	}
	admin, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	name := fmt.Sprintf("livestream_%d", time.Now().UnixNano())
	if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
		t.Fatalf("create database: %v", err)
	}
	t.Cleanup(func() {
		admin.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)")
		sqlDB, _ := admin.DB()
		sqlDB.Close()
	})
	return dsn + " dbname=" + name
}

func openPostgres(t *testing.T, dsn string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() {
		sqlDB, _ := db.DB()
		sqlDB.Close()
	})
	return db
}

// teamStreamDBs is a SQLite file, and a fresh Postgres database when
// AGENTRQ_TEST_POSTGRES_DSN is set.
func teamStreamDBs(t *testing.T) map[string]*gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+filepath.Join(t.TempDir(), "a.db")+"?_pragma=busy_timeout(5000)"),
		&gorm.Config{TranslateError: true, Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	dbs := map[string]*gorm.DB{"sqlite": db}
	if os.Getenv("AGENTRQ_TEST_POSTGRES_DSN") != "" {
		dbs["postgres"] = openPostgres(t, freshPostgres(t))
	}
	return dbs
}

// streamEvent is one event read off a stream.
type streamEvent struct {
	Type    string         `json:"type"`
	TeamID  string         `json:"teamId"`
	Payload map[string]any `json:"payload"`
}

// drain is every event waiting on ch.
func drain(t *testing.T, ch chan []byte) []streamEvent {
	t.Helper()
	var out []streamEvent
	for {
		select {
		case line := <-ch:
			var e streamEvent
			if err := json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(string(line), "data: "))), &e); err != nil {
				t.Fatal(err)
			}
			out = append(out, e)
		default:
			return out
		}
	}
}

type fakeTeamMembers struct {
	members []base.TeamMemberWithUser
	err     error
	asked   []int64
}

func (f *fakeTeamMembers) ListTeamMembers(_ context.Context, teamID int64) ([]base.TeamMemberWithUser, error) {
	f.asked = append(f.asked, teamID)
	return f.members, f.err
}

// noIssues is a publisher's repository with teams and no issues.
type noIssues struct{ ownerTeams }

func (noIssues) ListIssueTeams(context.Context, []int64) ([]projectmodel.Issue, error) {
	return nil, nil
}

// liveRepo is both repositories, as the app hands them to the publisher.
type liveRepo struct {
	coreRepo
	projectRepo
}

type (
	coreRepo    = base.Repository
	projectRepo = projectrepo.Repository
)
