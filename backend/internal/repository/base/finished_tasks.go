// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// finishedStatuses are the statuses of a task nobody works on any more.
var finishedStatuses = []string{"completed", "rejected"}

// finishedTasks is the user's finished tasks untouched since before: neither
// the row, nor a message, a tool call or the plan, which touch no row but
// their own. One a doc is linked to stays as long as the doc: the doc shows
// the task's status and ticks its item by it.
func finishedTasks(db *gorm.DB, userID int64, before time.Time) *gorm.DB {
	// SQLite compares times as text, which holds only in the zone they were
	// written in: the server's own.
	before = before.Local()
	return db.Model(&model.Task{}).
		Where("tasks.user_id = ? AND tasks.updated_at < ? AND tasks.status IN ?", userID, before, finishedStatuses).
		Where("NOT EXISTS (SELECT 1 FROM messages m WHERE m.task_id = tasks.id AND m.created_at >= ?)", before).
		Where("NOT EXISTS (SELECT 1 FROM tool_calls c WHERE c.task_id = tasks.id AND c.created_at >= ?)", before).
		// A plan's time is written in UTC, unlike the others.
		Where("NOT EXISTS (SELECT 1 FROM task_plans p WHERE p.id = tasks.id AND p.updated_at >= ?)", before.UTC()).
		Where("NOT EXISTS (SELECT 1 FROM pano_doc_tasks d WHERE d.task_id = tasks.id)")
}

// editedAfter is how old a finished task's last change is when an edit in
// place of one of its messages is written down on the task: so the task may be
// taken for that much older than it is, never more.
const editedAfter = time.Hour

// messageEdited keeps a finished task whose message was edited in place from
// being taken for untouched: the message has no time of its own for it. A
// task still worked on, or just finished, is left alone, so a card that moves
// reorders no list. Nor is a task whose row another holds: the message is held
// already, and a workspace's id reset takes the tasks before their messages.
func messageEdited(tx *gorm.DB, taskID int64) error {
	now := time.Now()
	free := tx.Model(&model.Task{}).Clauses(clause.Locking{Strength: "NO KEY UPDATE", Options: "SKIP LOCKED"}).Select("id").
		Where("id = ? AND status IN ? AND updated_at < ?", taskID, finishedStatuses, now.Add(-editedAfter))
	return tx.Model(&model.Task{}).Where("id IN (?)", free).
		UpdateColumn("updated_at", now).Error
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
// and nothing deleted, for any other, or one somebody is touching.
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
// compared here and not by the database: SQLite compares them as text. On
// Postgres it takes a row at once or not at all, so nobody and it ever wait
// for each other: whoever holds one is touching the task.
func heldFinishedTask(tx *gorm.DB, workspaceID, taskID, userID int64, before time.Time) error {
	if tx.Name() != "postgres" {
		// SQLite locks no row; see heldMessage.
		if err := tx.Model(&model.Task{}).Where("1 = 0").UpdateColumn("status", "").Error; err != nil {
			return err
		}
	}
	now := clause.Locking{Strength: "UPDATE", Options: "NOWAIT"}
	var t model.Task
	err := tx.Clauses(now).Select("id", "status", "updated_at").
		Where("id = ? AND workspace_id = ? AND user_id = ?", taskID, workspaceID, userID).Take(&t).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || heldByAnother(err) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	var messages []int64
	err = tx.Clauses(now).Model(&model.Message{}).Where("task_id = ?", taskID).Pluck("id", &messages).Error
	if heldByAnother(err) {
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
	var plan model.TaskPlan
	if err := tx.Select("id", "updated_at").Where("id = ?", taskID).Limit(1).Find(&plan).Error; err != nil {
		return err
	}
	var docs int64
	if err := tx.Model(&model.PanoDocTask{}).Where("task_id = ?", taskID).Count(&docs).Error; err != nil {
		return err
	}
	touched = append(touched, last.CreatedAt, call.CreatedAt, plan.UpdatedAt)
	if docs > 0 || !slices.Contains(finishedStatuses, t.Status) || slices.ContainsFunc(touched, func(at time.Time) bool { return !at.Before(before) }) {
		return ErrNotFound
	}
	return nil
}

// heldByAnother is whether err is Postgres' answer to NOWAIT.
func heldByAnother(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "55P03" // lock_not_available
}
