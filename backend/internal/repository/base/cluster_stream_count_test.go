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

// Each instance has one row, replaced by its next save; the list is by
// instance id, and a delete removes only the instance named.
func TestClusterStreamCounts(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.ClusterStreamCount{}); err != nil {
		t.Fatal(err)
	}
	repo := New(&mockDB{db: db})
	ctx := context.Background()
	at := time.Date(2026, 12, 14, 8, 0, 0, 0, time.UTC)

	for _, row := range []model.ClusterStreamCount{
		{InstanceID: "b", ByAccount: `{"7":1}`, UpdatedAt: at},
		{InstanceID: "a", ByAccount: `{}`, UpdatedAt: at},
		{InstanceID: "b", ByAccount: `{"7":2}`, UpdatedAt: at.Add(15 * time.Second)},
	} {
		if err := repo.SaveClusterStreamCount(ctx, row); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := repo.ListClusterStreamCounts(ctx)
	if err != nil || len(rows) != 2 || rows[0].InstanceID != "a" || rows[1].InstanceID != "b" ||
		rows[1].ByAccount != `{"7":2}` || !rows[1].UpdatedAt.Equal(at.Add(15*time.Second)) {
		t.Fatalf("rows = %+v, %v", rows, err)
	}

	if err := repo.DeleteClusterStreamCount(ctx, "b"); err != nil {
		t.Fatal(err)
	}
	if err := repo.DeleteClusterStreamCount(ctx, "gone"); err != nil {
		t.Fatalf("deleting a missing row: %v", err)
	}
	if rows, err := repo.ListClusterStreamCounts(ctx); err != nil || len(rows) != 1 || rows[0].InstanceID != "a" {
		t.Fatalf("after the delete: %+v, %v", rows, err)
	}
}
