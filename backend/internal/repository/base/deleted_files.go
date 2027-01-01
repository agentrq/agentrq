// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"encoding/json"
	"slices"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// Deleting rows answers the files they named from the rows it really deleted,
// so a message written while the deletion ran keeps none behind.
var (
	messageFiles = clause.Returning{Columns: []clause.Column{{Name: "task_id"}, {Name: "attachments"}}}
	taskFiles    = clause.Returning{Columns: []clause.Column{{Name: "id"}, {Name: "parent_id"}, {Name: "attachments"}}}
)

// namedFiles are the files the attachments columns of the deleted tasks, and
// of their deleted messages, name.
func namedFiles(tasks []model.Task, messages []model.Message) []model.TaskAttachment {
	parents := make(map[int64]int64, len(tasks))
	var out []model.TaskAttachment
	for _, t := range tasks {
		parents[t.ID] = t.ParentID
		out = appendFiles(out, t.ID, t.ParentID, t.Attachments)
	}
	for _, m := range messages {
		out = appendFiles(out, m.TaskID, parents[m.TaskID], m.Attachments)
	}
	return out
}

// appendFiles adds the files an attachments column of the task's names.
func appendFiles(out []model.TaskAttachment, taskID, parentID int64, column []byte) []model.TaskAttachment {
	var atts []storedAttachment
	if json.Unmarshal(column, &atts) != nil {
		return out // none, or not a list
	}
	for _, a := range atts {
		if a.ID != "" {
			out = append(out, model.TaskAttachment{TaskID: taskID, ParentID: parentID, ID: a.ID, MimeType: a.MimeType, URL: a.URL})
		}
	}
	return out
}

// fileNamerBatch is how many task ids one statement names: a whole
// workspace's deletion has more than a statement may bind.
const fileNamerBatch = 500

// AnyAccount is, where an account is asked for, the tasks of every one: a run
// and its schedule are of two when the workspace of one was moved to another.
const AnyAccount int64 = 0

// ListTaskFiles reads the files that the account's tasks ids, and their
// messages, name.
func (r *repository) ListTaskFiles(ctx context.Context, userID int64, ids []int64) ([]model.TaskAttachment, error) {
	return r.listFilesIn(ctx, userID, ids, func(q *gorm.DB, some []int64) *gorm.DB { return q.Where("tasks.id IN ?", some) })
}

// ListRunFiles is ListTaskFiles for the tasks under parentIDs: a schedule's
// runs name its files.
func (r *repository) ListRunFiles(ctx context.Context, userID int64, parentIDs []int64) ([]model.TaskAttachment, error) {
	return r.listFilesIn(ctx, userID, parentIDs, func(q *gorm.DB, some []int64) *gorm.DB { return q.Where("tasks.parent_id IN ?", some) })
}

// ListAccountFiles is ListTaskFiles for every task of the account.
func (r *repository) ListAccountFiles(ctx context.Context, userID int64) ([]model.TaskAttachment, error) {
	return r.listFiles(ctx, userID, func(q *gorm.DB) *gorm.DB { return q })
}

func (r *repository) listFilesIn(ctx context.Context, userID int64, ids []int64, of func(q *gorm.DB, some []int64) *gorm.DB) ([]model.TaskAttachment, error) {
	var out []model.TaskAttachment
	for batch := range slices.Chunk(ids, fileNamerBatch) {
		files, err := r.listFiles(ctx, userID, func(q *gorm.DB) *gorm.DB { return of(q, batch) })
		if err != nil {
			return nil, err
		}
		out = append(out, files...)
	}
	return out, nil
}

// fileRow is an attachments column, and the task it is read for.
type fileRow struct {
	TaskID, ParentID int64
	Attachments      []byte
}

func (r *repository) listFiles(ctx context.Context, userID int64, of func(*gorm.DB) *gorm.DB) ([]model.TaskAttachment, error) {
	return listFiles(r.conn(ctx), userID, of)
}

func listFiles(db *gorm.DB, userID int64, of func(*gorm.DB) *gorm.DB) ([]model.TaskAttachment, error) {
	theirs := func(q *gorm.DB) *gorm.DB {
		if userID != AnyAccount {
			q = q.Where("tasks.user_id = ?", userID)
		}
		return of(q)
	}
	var ofTasks, ofMessages []fileRow
	if err := theirs(db.Model(&model.Task{}).Select("id AS task_id, parent_id, attachments").
		Where("attachments IS NOT NULL")).
		Find(&ofTasks).Error; err != nil {
		return nil, err
	}
	if err := theirs(db.Model(&model.Message{}).Select("messages.task_id, tasks.parent_id, messages.attachments").
		Joins("JOIN tasks ON tasks.id = messages.task_id").
		Where("messages.attachments IS NOT NULL")).
		Find(&ofMessages).Error; err != nil {
		return nil, err
	}
	return filesOf(append(ofTasks, ofMessages...)), nil
}

func filesOf(rows []fileRow) []model.TaskAttachment {
	var out []model.TaskAttachment
	for _, rw := range rows {
		out = appendFiles(out, rw.TaskID, rw.ParentID, rw.Attachments)
	}
	return out
}

// ListStrandedRunFiles reads the files that the account's tasks whose parent
// is gone name. A run made a schedule itself hands its own schedule's files
// on, so with both gone only this finds who still names them. Every
// account's count once a workspace was moved: it may have taken either away.
func (r *repository) ListStrandedRunFiles(ctx context.Context, userID int64) ([]model.TaskAttachment, error) {
	var rows []fileRow
	if err := r.conn(ctx).Model(&model.Task{}).Select("id AS task_id, parent_id, attachments").
		Where("(user_id = ? OR EXISTS (?)) AND parent_id <> 0 AND attachments IS NOT NULL", userID,
			r.conn(ctx).Model(&model.Workspace{}).Select("1").Where("moved_at IS NOT NULL")).
		Where("NOT EXISTS (SELECT 1 FROM tasks AS parents WHERE parents.id = tasks.parent_id)").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	return filesOf(rows), nil
}

// filesOthersName are the files that tasks of other accounts name too: of a
// schedule and its runs, a workspace moved may have left one behind.
func filesOthersName(tx *gorm.DB, userID int64) (map[string]bool, error) {
	files, err := listFiles(tx, AnyAccount, func(q *gorm.DB) *gorm.DB {
		return q.Where("tasks.user_id <> ?", userID).
			Where("tasks.id IN (SELECT parent_id FROM tasks AS mine WHERE mine.user_id = ? AND mine.parent_id <> 0)"+
				" OR tasks.parent_id IN (SELECT parent_id FROM tasks AS mine WHERE mine.user_id = ? AND mine.parent_id <> 0)"+
				" OR tasks.parent_id IN (SELECT id FROM tasks AS mine WHERE mine.user_id = ?)", userID, userID, userID)
	})
	named := make(map[string]bool, len(files))
	for _, f := range files {
		named[f.ID] = true
	}
	return named, err
}
