// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package livestream

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type sqliteConn struct{ db *gorm.DB }

func (c sqliteConn) Conn(context.Context) *gorm.DB { return c.db }
func (c sqliteConn) Close(context.Context)         {}

const (
	memUser   = int64(482467435371298817)
	memParent = int64(10)
)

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
