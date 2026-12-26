// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"slices"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// finishedStatuses are the statuses of a task nobody works on any more.
var finishedStatuses = []string{"completed", "rejected"}

// finishedTasks is the user's finished tasks untouched since before: neither
// the row, nor a message, nor a tool call, which touch no row but their own.
func finishedTasks(db *gorm.DB, userID int64, before time.Time) *gorm.DB {
	// SQLite compares times as text, which holds only in the zone they were
	// written in: the server's own.
	before = before.Local()
	return db.Model(&model.Task{}).
		Where("tasks.user_id = ? AND tasks.updated_at < ? AND tasks.status IN ?", userID, before, finishedStatuses).
		Where("NOT EXISTS (SELECT 1 FROM messages m WHERE m.task_id = tasks.id AND m.created_at >= ?)", before).
		Where("NOT EXISTS (SELECT 1 FROM tool_calls c WHERE c.task_id = tasks.id AND c.created_at >= ?)", before)
}

// CountFinishedTasks counts the user's finished tasks untouched since before.
func (r *repository) CountFinishedTasks(ctx context.Context, userID int64, before time.Time) (int64, error) {
	var n int64
	err := finishedTasks(r.conn(ctx), userID, before).Count(&n).Error
	return n, err
}

// ListFinishedTasks returns up to limit of the user's finished tasks untouched
// since before, by id, from after afterID on: each its id and workspace alone.
func (r *repository) ListFinishedTasks(ctx context.Context, userID int64, before time.Time, afterID int64, limit int) ([]model.Task, error) {
	var tasks []model.Task
	err := finishedTasks(r.conn(ctx), userID, before).Where("tasks.id > ?", afterID).
		Select("id", "workspace_id").Order("tasks.id asc").Limit(limit).Find(&tasks).Error
	return tasks, err
}

// DeleteFinishedTask is DeleteTask for a task that is still finished and
// untouched since before, read again once nobody can touch it; ErrNotFound,
// and nothing deleted, for any other.
func (r *repository) DeleteFinishedTask(ctx context.Context, workspaceID, taskID, userID int64, before time.Time) error {
	return r.change(ctx, func(tx *gorm.DB) error {
		if err := heldFinishedTask(tx, workspaceID, taskID, userID, before); err != nil {
			return err
		}
		return deleteTask(tx, workspaceID, taskID, userID)
	})
}

// heldFinishedTask keeps every change to the task waiting until tx ends, a
// new message and tool call of its too, which on Postgres need its row; then
// it reads whether the task is as DeleteFinishedTask says. The times are
// compared here and not by the database: SQLite compares them as text.
func heldFinishedTask(tx *gorm.DB, workspaceID, taskID, userID int64, before time.Time) error {
	if tx.Name() != "postgres" {
		// SQLite locks no row; see heldMessage.
		if err := tx.Model(&model.Task{}).Where("1 = 0").UpdateColumn("status", "").Error; err != nil {
			return err
		}
	}
	var t model.Task
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id", "status", "updated_at").
		Where("id = ? AND workspace_id = ? AND user_id = ?", taskID, workspaceID, userID).Take(&t).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	touched := []time.Time{t.UpdatedAt}
	// Ids grow with time, so the last one is the newest.
	var last model.Message
	if err := tx.Select("id", "created_at").Where("task_id = ?", taskID).Order("id desc").Limit(1).Find(&last).Error; err != nil {
		return err
	}
	var call model.ToolCall
	if err := tx.Select("id", "created_at").Where("task_id = ?", taskID).Order("id desc").Limit(1).Find(&call).Error; err != nil {
		return err
	}
	touched = append(touched, last.CreatedAt, call.CreatedAt)
	if !slices.Contains(finishedStatuses, t.Status) || slices.ContainsFunc(touched, func(at time.Time) bool { return !at.Before(before) }) {
		return ErrNotFound
	}
	return nil
}
