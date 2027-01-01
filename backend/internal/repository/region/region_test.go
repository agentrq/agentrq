// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package region

import (
	"context"
	"errors"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

type dbConn struct{ db *gorm.DB }

func (c dbConn) Conn(context.Context) *gorm.DB { return c.db }
func (c dbConn) Close(context.Context)         {}

func TestRepository(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { sqlDB.Close() })
	if err := db.AutoMigrate(&model.ServerRegion{}, &model.User{}, &model.Workspace{}, &model.MergedWorkspace{}); err != nil {
		t.Fatal(err)
	}
	ctx, r := context.Background(), New(dbConn{db})

	if id, err := r.Recorded(ctx); id != "" || err != nil {
		t.Fatalf("before any: %q, %v", id, err)
	}
	for _, want := range []string{"us", "us", "eu"} {
		if err := r.Record(ctx, want); err != nil {
			t.Fatal(err)
		}
		if id, err := r.Recorded(ctx); id != want || err != nil {
			t.Fatalf("Recorded = %q, %v, want %q", id, err, want)
		}
	}
	var rows int64
	if db.Model(&model.ServerRegion{}).Count(&rows); rows != 1 {
		t.Fatalf("%d rows, want 1", rows)
	}

	if has, err := r.HasAccounts(ctx); has || err != nil {
		t.Fatalf("no accounts: %v, %v", has, err)
	}
	if err := db.Create(&model.User{ID: 7, Email: "a@example.com"}).Error; err != nil {
		t.Fatal(err)
	}
	if has, err := r.HasAccounts(ctx); !has || err != nil {
		t.Fatalf("an account: %v, %v", has, err)
	}

	sqlDB.Close()
	if _, err := r.Recorded(ctx); !errors.Is(err, ErrRead) {
		t.Errorf("Recorded: %v", err)
	}
	if err := r.Record(ctx, "us"); !errors.Is(err, ErrRecord) {
		t.Errorf("Record: %v", err)
	}
	if _, err := r.HasAccounts(ctx); !errors.Is(err, ErrAccounts) {
		t.Errorf("HasAccounts: %v", err)
	}
}
