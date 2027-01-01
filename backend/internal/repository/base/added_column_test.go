// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/datatypes"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
	"github.com/agentrq/agentrq/backend/internal/service/tasklatency"
)

// While two releases share a database, the older one reads tables the newer one
// has added columns to. On Postgres a statement answering * then fails once on
// every connection that had it cached. So none does, with the config the
// server opens its database with.
func TestAddedColumnFailsNoRead(t *testing.T) {
	forEachServerDB(t, func(t *testing.T, open func(*gorm.Config) *gorm.DB, pg bool) {
		ctx := context.Background()
		config := dbconn.GormConfig()
		config.Logger = logger.Default.LogMode(logger.Silent)
		db := open(config)
		tables := []any{&model.Workspace{}, &model.Task{}, &model.Message{}, &model.ToolCall{}, &model.TaskStateTransition{},
			&model.SlackWorkspaceLink{}, &model.SiteShare{}, &model.SiteShareEnd{}, &model.SiteBrowser{},
			&model.HourlyTaskLatency{}, &model.DailyTaskLatency{}, &model.MonthlyTaskLatency{}}
		if err := db.AutoMigrate(tables...); err != nil {
			t.Fatal(err)
		}
		var starred []string
		note := func(tx *gorm.DB) {
			q := tx.Statement.SQL.String()
			if strings.Contains(q, "SELECT *") || strings.Contains(q, "RETURNING *") || strings.Contains(q, ".*") {
				starred = append(starred, q)
			}
		}
		for _, err := range []error{
			db.Callback().Query().After("gorm:query").Register("star", note),
			db.Callback().Row().After("gorm:row").Register("star", note),
			db.Callback().Update().After("gorm:update").Register("star", note),
			db.Callback().Delete().After("gorm:delete").Register("star", note),
		} {
			if err != nil {
				t.Fatal(err)
			}
		}

		r := New(&mockDB{db: db})
		const user, ws, task, msg, call = 1, 10, 100, 1000, 2000
		for _, row := range []any{
			&model.Workspace{ID: ws, UserID: user, Name: "w"},
			&model.Task{ID: task, WorkspaceID: ws, UserID: user, Title: "t", Status: "ongoing"},
			&model.Message{ID: msg, TaskID: task, UserID: user, Sender: "agent", Metadata: datatypes.JSON(`{"status":"pending"}`)},
			&model.ToolCall{ID: call, TaskID: task, WorkspaceID: ws},
			&model.SlackWorkspaceLink{WorkspaceID: ws, SlackChannelID: "C1", TeamID: "T1"},
			&model.DailyTaskLatency{PeriodStart: 100, UserID: user, WorkspaceID: ws, Count: 1},
			&model.SiteBrowser{UserID: user, BrowserID: "b", ConnectionID: 1, UpdatedAt: time.Now()},
		} {
			if err := db.Create(row).Error; err != nil {
				t.Fatal(err)
			}
		}
		share := model.SiteShare{ID: 3000, UserID: user, WorkspaceID: ws, Origin: "https://example.com", BrowserID: "b"}
		if _, err := r.UpsertSiteShare(ctx, share, 1, false); err != nil {
			t.Fatal(err)
		}

		statements := func() {
			t.Helper()
			must := func(what string, err error) {
				t.Helper()
				if err != nil {
					t.Errorf("%s: %v", what, err)
				}
			}
			_, err := r.GetTask(ctx, ws, task, user)
			must("GetTask", err)
			_, err = r.SystemGetTask(ctx, task)
			must("SystemGetTask", err)
			_, err = r.SystemGetMessage(ctx, msg)
			must("SystemGetMessage", err)
			_, err = r.ListMessages(ctx, task)
			must("ListMessages", err)
			m, err := r.MergeMessageMetadata(ctx, task, msg, func(card map[string]any) error { card["seen"] = true; return nil })
			must("MergeMessageMetadata", err)
			if string(m.Metadata) != `{"seen":true,"status":"pending"}` {
				t.Errorf("merged %s", m.Metadata)
			}
			tc, err := r.UpdateToolCallStatus(ctx, call, "completed", "out")
			must("UpdateToolCallStatus", err)
			if tc.ID != call || tc.Status != "completed" || tc.TaskID != task {
				t.Errorf("tool call returned %+v", tc)
			}
			links, err := r.ListSlackWorkspaceLinksByChannel(ctx, "C1")
			must("ListSlackWorkspaceLinksByChannel", err)
			if len(links) != 1 || links[0].TeamID != "T1" || links[0].UserID != user {
				t.Errorf("links %+v", links)
			}
			rollups, err := r.ListTaskLatencyRollups(ctx, tasklatency.Day, ws, user, 0, 200)
			must("ListTaskLatencyRollups", err)
			if len(rollups) != 1 || rollups[0].Count != 1 {
				t.Errorf("rollups %+v", rollups)
			}
			must("AggregateMonthlyTaskLatency", r.AggregateMonthlyTaskLatency(ctx, 0, 200))
			must("moveTaskLatencyRollups", db.Transaction(func(tx *gorm.DB) error { return moveTaskLatencyRollups(tx, ws, ws+1) }))
			must("moveTaskLatencyRollups back", db.Transaction(func(tx *gorm.DB) error { return moveTaskLatencyRollups(tx, ws+1, ws) }))
			// Each run ends the share made before it, and reads what it ended.
			ended, err := r.DeleteSiteShare(ctx, model.SiteBrowser{UserID: user, BrowserID: "b", ConnectionID: 1}, share.Origin)
			must("DeleteSiteShare", err)
			if !ended {
				t.Error("the share was not ended")
			}
			_, err = r.UpsertSiteShare(ctx, share, 1, false)
			must("UpsertSiteShare", err)
		}
		statements()
		for _, m := range tables {
			if err := db.Exec("ALTER TABLE " + tableName(db, m) + " ADD COLUMN added_later text").Error; err != nil {
				t.Fatal(err)
			}
		}
		statements()
		for _, q := range starred {
			t.Errorf("answers every column: %s", q)
		}

		if !pg {
			return
		}
		// The premise: without the config, the same read fails.
		plain := open(&gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
		old := New(&mockDB{db: plain})
		if _, err := old.SystemGetMessage(ctx, msg); err != nil {
			t.Fatal(err)
		}
		if err := db.Exec("ALTER TABLE messages ADD COLUMN added_last text").Error; err != nil {
			t.Fatal(err)
		}
		if _, err := old.SystemGetMessage(ctx, msg); err == nil || !strings.Contains(err.Error(), "cached plan must not change result type") {
			t.Errorf("a read of * after an added column: %v", err)
		}
	})
}

// forEachServerDB runs fn on a SQLite file and, when
// AGENTRQ_TEST_POSTGRES_DSN names one, on a database of its own. open gives a
// pool of one connection, so a statement it cached is the one run again.
func forEachServerDB(t *testing.T, fn func(t *testing.T, open func(*gorm.Config) *gorm.DB, pg bool)) {
	t.Helper()
	open := func(t *testing.T, d func() gorm.Dialector) func(*gorm.Config) *gorm.DB {
		return func(config *gorm.Config) *gorm.DB {
			db, err := gorm.Open(d(), config)
			if err != nil {
				t.Fatal(err)
			}
			sqlDB, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			sqlDB.SetMaxOpenConns(1)
			t.Cleanup(func() { _ = sqlDB.Close() })
			return db
		}
	}
	t.Run("sqlite", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "agentrq.db")
		fn(t, open(t, func() gorm.Dialector { return sqlite.Open("file:" + path) }), false)
	})
	dsn := os.Getenv("AGENTRQ_TEST_POSTGRES_DSN")
	if dsn == "" {
		return
	}
	t.Run("postgres", func(t *testing.T) {
		admin := openSharedDB(t, postgres.Open(dsn))
		name := fmt.Sprintf("added_column_%d", time.Now().UnixNano())
		if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { admin.Exec("DROP DATABASE " + name + " WITH (FORCE)") })
		fn(t, open(t, func() gorm.Dialector { return postgres.Open(dsn + " dbname=" + name) }), true)
	})
}
