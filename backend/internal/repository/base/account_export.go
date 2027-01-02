// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/accounts"
)

// The reads an account's data export is made of: everything the account
// owns, in an order that does not change between two exports.

// RecordAccountExport keeps one download of the account's data, to count, and
// so that the account is not moved to another while the file is written: one
// that is moving is ErrAccountMoving.
func (r *repository) RecordAccountExport(ctx context.Context, e model.AccountExport) error {
	return r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		if err := accounts.Share(tx); err != nil {
			return err
		}
		// One that is not there is not moved either.
		if err := r.lockAccount(tx, e.UserID); err != nil && !errors.Is(err, ErrNoAccount) {
			return err
		}
		if err := settled(tx, e.UserID); err != nil {
			return err
		}
		return tx.Create(&e).Error
	})
}

// EndAccountExport says the file of a download is written, or given up.
func (r *repository) EndAccountExport(ctx context.Context, id int64) error {
	return r.conn(ctx).Model(&model.AccountExport{}).Where("id = ?", id).UpdateColumn("busy_until", nil).Error
}

// ForgetAccountExport removes a download RecordAccountExport kept, one that
// was refused.
func (r *repository) ForgetAccountExport(ctx context.Context, id int64) error {
	return r.conn(ctx).Where("id = ?", id).Delete(&model.AccountExport{}).Error
}

// ListAccountExportsSince returns when a file was downloaded since a time,
// oldest first.
func (r *repository) ListAccountExportsSince(ctx context.Context, of FileOf, since time.Time) ([]time.Time, error) {
	times := []time.Time{}
	err := of.rows(r.conn(ctx).Model(&model.AccountExport{})).Where("created_at > ?", since).
		Order("created_at asc, id asc").Pluck("created_at", &times).Error
	return times, err
}

// workspacesOf is the ids of the account's workspaces, as a subquery.
func workspacesOf(db *gorm.DB, userID int64) *gorm.DB {
	return db.Model(&model.Workspace{}).Select("id").Where("user_id = ?", userID)
}

// ExportPresets returns every preset of the account, its own and its
// workspaces'. One left of a workspace that is gone is nobody's to move.
func (r *repository) ExportPresets(ctx context.Context, userID int64) ([]model.Preset, error) {
	presets := []model.Preset{}
	db := r.conn(ctx)
	err := db.Where("user_id = ? AND (workspace_id = 0 OR workspace_id IN (?))", userID, workspacesOf(db, userID)).Order("workspace_id asc, name asc").Find(&presets).Error
	return presets, err
}

// ExportMemories returns up to limit memories of the account's workspaces, by
// workspace and name, after the one of that name in afterWorkspace. One left of
// a workspace that is gone is nobody's to move.
func (r *repository) ExportMemories(ctx context.Context, userID, afterWorkspace int64, afterName string, limit int) ([]model.Memory, error) {
	memories := []model.Memory{}
	db := r.conn(ctx)
	err := db.Where("user_id = ? AND workspace_id IN (?) AND (workspace_id > ? OR (workspace_id = ? AND name > ?))", userID, workspacesOf(db, userID), afterWorkspace, afterWorkspace, afterName).
		Order("workspace_id asc, name asc").Limit(limit).Find(&memories).Error
	return memories, err
}

// ExportPanoFiles returns the files of the given docs, oldest first within
// each.
func (r *repository) ExportPanoFiles(ctx context.Context, docIDs []int64) ([]model.PanoFile, error) {
	files := []model.PanoFile{}
	err := r.conn(ctx).Where("doc_id IN ?", docIDs).Order("doc_id asc, id asc").Find(&files).Error
	return files, err
}

// ExportPanoDocs returns up to limit of the account's Pano docs after afterID,
// by id, that have not expired by now, with their markdown.
func (r *repository) ExportPanoDocs(ctx context.Context, userID int64, now time.Time, afterID int64, limit int) ([]model.PanoDoc, error) {
	docs := []model.PanoDoc{}
	err := r.conn(ctx).Where("user_id = ? AND id > ? AND expires_at > ?", userID, afterID, now).Order("id asc").Limit(limit).Find(&docs).Error
	return docs, err
}

// ExportEventTriggers returns every trigger of the account's events.
func (r *repository) ExportEventTriggers(ctx context.Context, userID int64) ([]model.EventTrigger, error) {
	triggers := []model.EventTrigger{}
	err := r.conn(ctx).Where("user_id = ?", userID).Order("id asc").Find(&triggers).Error
	return triggers, err
}

// ExportWorkflowSteps returns every step of the account's workflows.
func (r *repository) ExportWorkflowSteps(ctx context.Context, userID int64) ([]model.WorkflowStep, error) {
	steps := []model.WorkflowStep{}
	err := r.conn(ctx).Where("user_id = ?", userID).Order("id asc").Find(&steps).Error
	return steps, err
}

// ExportTasks returns up to limit of the account's tasks after afterID, by
// id, so a caller reads them all a page at a time and none twice.
func (r *repository) ExportTasks(ctx context.Context, userID, afterID int64, limit int) ([]model.Task, error) {
	tasks := []model.Task{}
	err := r.conn(ctx).Where("user_id = ? AND id > ?", userID, afterID).Order("id asc").Limit(limit).Find(&tasks).Error
	return tasks, err
}

// ExportMessages returns the messages of the given tasks, oldest first within
// each task. The caller has read the tasks as the account's own.
func (r *repository) ExportMessages(ctx context.Context, taskIDs []int64) ([]model.Message, error) {
	messages := []model.Message{}
	if len(taskIDs) == 0 {
		return messages, nil
	}
	err := r.conn(ctx).Where("task_id IN ?", taskIDs).Find(&messages).Error
	inTheOrderMade(messages)
	return messages, err
}

// ExportTaskBlockers returns what every task of the account waits on.
func (r *repository) ExportTaskBlockers(ctx context.Context, userID int64) ([]model.TaskBlocker, error) {
	links := []model.TaskBlocker{}
	err := r.conn(ctx).Select("task_id", "blocker_id").Where("user_id = ?", userID).Order("task_id asc, blocker_id asc").Find(&links).Error
	return links, err
}

// ExportPanoDocTasks returns the links of the account's docs to tasks.
func (r *repository) ExportPanoDocTasks(ctx context.Context, userID int64) ([]model.PanoDocTask, error) {
	links := []model.PanoDocTask{}
	docs := r.conn(ctx).Model(&model.PanoDoc{}).Select("id").Where("user_id = ?", userID)
	err := r.conn(ctx).Select("doc_id", "task_id", "unticked").Where("user_id = ? AND doc_id IN (?)", userID, docs).Order("doc_id asc, task_id asc").Find(&links).Error
	return links, err
}
