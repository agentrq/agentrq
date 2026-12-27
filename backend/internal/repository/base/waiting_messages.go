// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"slices"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// waiting is idx_messages_waiting's own condition, word for word: SQLite uses
// a partial index for no other.
const waiting = "waits_for_agent"

// waitedOnChunk is how many workspaces one statement names: a database takes
// only so many values.
const waitedOnChunk = 1000

func (r *repository) ListTasksWaitedOn(ctx context.Context, workspaceIDs []int64) ([]model.Task, error) {
	var tasks []model.Task
	for ids := range slices.Chunk(workspaceIDs, waitedOnChunk) {
		var some []model.Task
		if err := r.conn(ctx).Select("id", "workspace_id", "user_id", "assignee", "status", "agent_id").
			Where("workspace_id IN ? AND id IN (?)", ids, r.conn(ctx).Model(&model.Message{}).Select("task_id").Where(waiting)).
			Order("id").Find(&some).Error; err != nil {
			return tasks, err
		}
		tasks = append(tasks, some...)
	}
	return tasks, nil
}

func (r *repository) ListWaitingMessages(ctx context.Context, taskID int64) ([]model.Message, error) {
	var msgs []model.Message
	err := r.conn(ctx).Where("task_id = ?", taskID).Where(waiting).Order("created_at, id").Find(&msgs).Error
	return msgs, err
}

func (r *repository) AgentHasMessages(ctx context.Context, taskID int64, ids []int64) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	res := r.conn(ctx).Model(&model.Message{}).Where("task_id = ? AND id IN ?", taskID, ids).Where("waits_for_agent OR not_delivered").
		UpdateColumns(map[string]any{"waits_for_agent": false, "not_delivered": false})
	return res.RowsAffected, res.Error
}

func (r *repository) HoldWaitingMessages(ctx context.Context, taskID int64) (int64, error) {
	res := r.conn(ctx).Model(&model.Message{}).Where("task_id = ?", taskID).Where(waiting).
		UpdateColumns(map[string]any{"waits_for_agent": false, "not_delivered": true})
	return res.RowsAffected, res.Error
}

func (r *repository) SendHeldMessage(ctx context.Context, t, was model.Task, messageID int64, waits bool, columns ...string) (model.Task, model.Message, error) {
	var m model.Message
	// What goes with the message was decided from was: given to a person or
	// moved since, the task is left, and the message keeps its mark.
	unchanged := func(now model.Task) error {
		if now.WorkspaceID != was.WorkspaceID || now.UserID != was.UserID || now.Assignee != was.Assignee || now.Status != was.Status {
			return ErrVersionConflict
		}
		return nil
	}
	res, err := r.updateTask(ctx, t, columns, unchanged, func(tx *gorm.DB) error {
		held := tx.Model(&model.Message{}).Where("id = ? AND task_id = ?", messageID, t.ID).Where("not_delivered").
			UpdateColumns(map[string]any{"waits_for_agent": waits, "not_delivered": false})
		if held.Error != nil {
			return held.Error
		}
		if held.RowsAffected == 0 {
			return ErrNotFound
		}
		return tx.Where("id = ?", messageID).Take(&m).Error
	})
	return res, m, err
}
