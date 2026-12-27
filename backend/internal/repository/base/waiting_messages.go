// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// waiting is idx_messages_waiting's own condition, word for word: SQLite uses
// a partial index for no other.
const waiting = "waits_for_agent"

func (r *repository) ListTasksWaitedOn(ctx context.Context) ([]model.Task, error) {
	var tasks []model.Task
	err := r.conn(ctx).Select("id", "workspace_id", "user_id", "assignee", "status", "agent_id").
		Where("id IN (?)", r.conn(ctx).Model(&model.Message{}).Select("task_id").Where(waiting)).
		Order("id").Find(&tasks).Error
	return tasks, err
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
	res := r.conn(ctx).Model(&model.Message{}).Where("task_id = ? AND id IN ?", taskID, ids).Where(waiting).UpdateColumn("waits_for_agent", false)
	return res.RowsAffected, res.Error
}

func (r *repository) DropWaitingMessages(ctx context.Context, taskID int64) (int64, error) {
	res := r.conn(ctx).Model(&model.Message{}).Where("task_id = ?", taskID).Where(waiting).UpdateColumn("waits_for_agent", false)
	return res.RowsAffected, res.Error
}
