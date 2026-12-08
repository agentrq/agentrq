// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// With no edition's hooks, as in the open-source edition, a task whose
// issue_id names an issue of an edition that is not there changes status,
// moves and is deleted as any task does; and a trigger into another target
// than a workspace is refused, as nothing could save it.
func TestATaskWithAnIssueIDWithoutHooks(t *testing.T) {
	old := hooks
	SetHooks(Hooks{})
	t.Cleanup(func() { SetHooks(old) })

	db := deleteTaskDB(t)
	repo := New(&mockDB{db: db})
	ctx := context.Background()
	now := time.Now()
	task := model.Task{ID: dtTaskID, CreatedAt: now, UpdatedAt: now, WorkspaceID: dtWorkspaceID, UserID: dtUserID,
		Status: "notstarted", Title: "on an issue", IssueID: 30}
	if err := db.Create(&task).Error; err != nil {
		t.Fatal(err)
	}

	task.Status = "ongoing"
	if _, err := repo.UpdateTask(ctx, task, "Status"); err != nil {
		t.Fatalf("a status change: %v", err)
	}
	var transitions int64
	if err := db.Model(&model.TaskStateTransition{}).Where("task_id = ?", dtTaskID).Count(&transitions).Error; err != nil || transitions != 1 {
		t.Errorf("transitions %d, %v", transitions, err)
	}
	task.WorkspaceID = dtWorkspaceID + 1
	moved, err := repo.UpdateTask(ctx, task, "WorkspaceID")
	if err != nil || moved.IssueID != 30 || moved.WorkspaceID != dtWorkspaceID+1 {
		t.Fatalf("a move: %+v, %v", moved, err)
	}
	if err := repo.DeleteTask(ctx, dtWorkspaceID+1, dtTaskID, dtUserID); err != nil {
		t.Fatalf("a deletion: %v", err)
	}

	if _, err := repo.CreateEventTrigger(ctx, model.EventTrigger{ID: 9, EventID: 1, UserID: dtUserID, ProjectID: 500, Title: "T"}); !errors.Is(err, ErrNoTriggerTarget) {
		t.Errorf("a trigger into a project: %v", err)
	}
}
