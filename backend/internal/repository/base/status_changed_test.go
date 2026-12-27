// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"gorm.io/gorm"
)

// A write says it changed the status only where the stored one differed.
func TestUpdateTaskSaysWhetherTheStatusChanged(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateTaskTables(t, db)
		ctx := context.Background()
		if err := db.Create(&model.Task{ID: 1, WorkspaceID: 5, UserID: 7, Status: "notstarted"}).Error; err != nil {
			t.Fatal(err)
		}
		for _, step := range []struct {
			status, column string
			changed        bool
		}{
			{"ongoing", "Status", true},
			{"ongoing", "Status", false},
			// The status a caller read earlier is not written, nor compared.
			{"completed", "Title", false},
			{"completed", "Status", true},
		} {
			updated, err := r.UpdateTask(ctx, model.Task{ID: 1, Status: step.status, UpdatedAt: time.Now()}, step.column)
			if err != nil || updated.StatusChanged != step.changed {
				t.Fatalf("%s %s: StatusChanged %v, %v; want %v", step.column, step.status, updated.StatusChanged, err, step.changed)
			}
		}
	})
}
