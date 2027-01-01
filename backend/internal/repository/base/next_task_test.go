// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"gorm.io/gorm"
)

// The next task is the longest waiting one among the agents asked for, 0 being
// the tasks that name none, however many others wait ahead of it.
func TestGetNextTaskKeepsToTheAgentsAskedFor(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, repo Repository) {
		keepsToTheAgentsAskedFor(t, db, repo)
	})
}

func keepsToTheAgentsAskedFor(t *testing.T, db *gorm.DB, repo Repository) {
	t.Helper()
	if err := db.AutoMigrate(&model.Task{}, &model.TaskBlocker{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	const ws, user = int64(100), int64(1)
	next := func(agents ...int64) int64 {
		t.Helper()
		got, err := repo.GetNextTask(ctx, ws, user, agents)
		if err != nil && !errors.Is(err, ErrNotFound) {
			t.Fatal(err)
		}
		return got.ID
	}
	for i := range 120 {
		if err := db.Create(&model.Task{ID: int64(i + 1), WorkspaceID: ws, UserID: user, Status: "notstarted", Assignee: "agent", AgentID: 7, SortOrder: float64(i + 1)}).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range []*model.Task{
		{ID: 201, WorkspaceID: ws, UserID: user, Status: "notstarted", Assignee: "agent", SortOrder: 500},
		{ID: 202, WorkspaceID: ws, UserID: user, Status: "notstarted", Assignee: "agent", AgentID: 8, SortOrder: 400},
	} {
		if err := db.Create(r).Error; err != nil {
			t.Fatal(err)
		}
	}

	// A row older than the column names no agent.
	if err := db.Create(&model.Task{ID: 203, WorkspaceID: ws, UserID: user, Status: "notstarted", Assignee: "agent", SortOrder: 450}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("UPDATE tasks SET agent_id = NULL WHERE id = ?", 203).Error; err != nil {
		t.Fatal(err)
	}
	if got := next(0); got != 203 {
		t.Errorf("a task with no agent column value: %d, want 203", got)
	}
	if err := db.Delete(&model.Task{}, "id = ?", 203).Error; err != nil {
		t.Fatal(err)
	}

	if got := next(0); got != 201 {
		t.Errorf("tasks naming no agent: %d, want 201", got)
	}
	if got := next(0, 8); got != 202 {
		t.Errorf("agent 8's or nobody's: %d, want 202", got)
	}
	if got := next(0, 7); got != 1 {
		t.Errorf("agent 7's or nobody's: %d, want 1", got)
	}
	if got := next(9); got != 0 {
		t.Errorf("agent 9's: %d, want none", got)
	}
	if got := next(); got != 0 {
		t.Errorf("no agent asked for: %d, want none", got)
	}
}
