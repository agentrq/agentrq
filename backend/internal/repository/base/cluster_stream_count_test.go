// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func clusterStreamCountsDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.ClusterStreamCount{}); err != nil {
		t.Fatal(err)
	}
	return db
}

// Each instance has one row, replaced by its next save and stamped with the
// database's clock, never the caller's; the list is by instance id, with
// that clock; a delete removes only the instance named.
func TestClusterStreamCounts(t *testing.T) {
	repo := New(&mockDB{db: clusterStreamCountsDB(t)})
	ctx := context.Background()
	callers := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)

	for _, row := range []model.ClusterStreamCount{
		{InstanceID: "b", ByAccount: `{"7":1}`, UpdatedAt: callers},
		{InstanceID: "a", ByAccount: `{}`},
		{InstanceID: "b", ByAccount: `{"7":2}`, UpdatedAt: callers},
	} {
		if err := repo.SaveClusterStreamCount(ctx, row); err != nil {
			t.Fatal(err)
		}
	}
	rows, now, err := repo.ListClusterStreamCounts(ctx)
	if err != nil || len(rows) != 2 || rows[0].InstanceID != "a" || rows[1].InstanceID != "b" || rows[1].ByAccount != `{"7":2}` {
		t.Fatalf("rows = %+v, %v", rows, err)
	}
	if d := time.Since(now); d < -time.Minute || d > time.Minute {
		t.Errorf("the database's clock = %v", now)
	}
	for _, row := range rows {
		if d := now.Sub(row.UpdatedAt); d < 0 || d > 5*time.Second {
			t.Errorf("%s written at %v, the database's clock %v", row.InstanceID, row.UpdatedAt, now)
		}
	}

	if err := repo.DeleteClusterStreamCount(ctx, "b"); err != nil {
		t.Fatal(err)
	}
	if err := repo.DeleteClusterStreamCount(ctx, "gone"); err != nil {
		t.Fatalf("deleting a missing row: %v", err)
	}
	if rows, _, err := repo.ListClusterStreamCounts(ctx); err != nil || len(rows) != 1 || rows[0].InstanceID != "a" {
		t.Fatalf("after the delete: %+v, %v", rows, err)
	}
}

// A prune removes the rows not written for the age given, by the
// database's clock, and keeps the rest.
func TestDeleteClusterStreamCountsOlderThan(t *testing.T) {
	db := clusterStreamCountsDB(t)
	repo := New(&mockDB{db: db})
	ctx := context.Background()
	for _, id := range []string{"fresh", "gone"} {
		if err := repo.SaveClusterStreamCount(ctx, model.ClusterStreamCount{InstanceID: id, ByAccount: `{}`}); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Model(&model.ClusterStreamCount{}).Where("instance_id = ?", "gone").
		Update("updated_at", time.Now().Add(-time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	if err := repo.DeleteClusterStreamCountsOlderThan(ctx, 10*time.Minute); err != nil {
		t.Fatal(err)
	}
	if rows, _, err := repo.ListClusterStreamCounts(ctx); err != nil || len(rows) != 1 || rows[0].InstanceID != "fresh" {
		t.Fatalf("after the prune: %+v, %v", rows, err)
	}
}

// With no database to ask the time of, a list or a prune fails.
func TestClusterStreamCountsWithNoClock(t *testing.T) {
	db := clusterStreamCountsDB(t)
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	_ = sqlDB.Close()
	repo := New(&mockDB{db: db})
	if _, _, err := repo.ListClusterStreamCounts(context.Background()); err == nil {
		t.Error("list on a closed database answered")
	}
	if err := repo.DeleteClusterStreamCountsOlderThan(context.Background(), time.Minute); err == nil {
		t.Error("prune on a closed database answered")
	}
}

// The clock scans as Postgres sends it, a time, and as SQLite does, UTC
// text; anything else is an error.
func TestDatabaseClockScan(t *testing.T) {
	at := time.Date(2026, 12, 14, 8, 0, 0, 0, time.UTC)
	var c databaseClock
	if err := c.Scan(at); err != nil || !c.Equal(at) {
		t.Errorf("a time = %v, %v", c.Time, err)
	}
	if err := c.Scan("2026-12-14 08:00:00"); err != nil || !c.Equal(at) {
		t.Errorf("text = %v, %v", c.Time, err)
	}
	if err := c.Scan("not a time"); err == nil {
		t.Error("bad text scanned")
	}
	if err := c.Scan(int64(1)); err == nil {
		t.Error("an int scanned")
	}
}
