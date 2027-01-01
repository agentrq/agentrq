// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

var dbT0 = time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)

// sharedDBTables are the tables forEachDB makes; a test migrates any other
// it needs.
var sharedDBTables = []any{&model.Workspace{}, &model.MergedWorkspace{}, &model.Skill{}, &model.SkillFile{}, &model.WorkspaceSkill{}, &model.PanoDoc{}}

func openSharedDB(t *testing.T, d gorm.Dialector) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(d, &gorm.Config{TranslateError: true, Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

// forEachDB runs fn on a SQLite file, with the pragmas the app opens it
// with, and on a database of its own on the Postgres
// AGENTRQ_TEST_POSTGRES_DSN names, when it is set, each with
// sharedDBTables.
func forEachDB(t *testing.T, fn func(t *testing.T, db *gorm.DB, r Repository)) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "agentrq.db")
	dbs := map[string]*gorm.DB{"sqlite": openSharedDB(t, sqlite.Open("file:"+path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_txlock=immediate"))}
	if dsn := os.Getenv("AGENTRQ_TEST_POSTGRES_DSN"); dsn != "" {
		admin := openSharedDB(t, postgres.Open(dsn))
		name := fmt.Sprintf("base_repo_%d", time.Now().UnixNano())
		if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { admin.Exec("DROP DATABASE " + name + " WITH (FORCE)") })
		dbs["postgres"] = openSharedDB(t, postgres.Open(dsn+" dbname="+name))
	}
	for name, db := range dbs {
		if err := db.AutoMigrate(sharedDBTables...); err != nil {
			t.Fatalf("%s: migrate: %v", name, err)
		}
		t.Run(name, func(t *testing.T) { fn(t, db, New(&mockDB{db: db})) })
	}
}

// countRows counts the rows of m's table where says.
func countRows(db *gorm.DB, m any, where string, args ...any) int64 {
	var n int64
	db.Model(m).Where(where, args...).Count(&n)
	return n
}
