// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"encoding/json"
	"slices"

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

// keeperBatch is how many task ids one statement names: a whole workspace's
// deletion has more than a statement may bind.
const keeperBatch = 500

// ListFileKeepers reads what may still name the files kept under the tasks
// ids: the attachments of those of them still there, and of the account's runs
// of them, which name their schedule's files.
func (r *repository) ListFileKeepers(ctx context.Context, userID int64, ids []int64) ([]model.TaskAttachment, error) {
	var rows []model.Task
	for batch := range slices.Chunk(ids, keeperBatch) {
		var some []model.Task
		if err := r.conn(ctx).Select("id", "parent_id", "attachments").
			Where("user_id = ? AND (id IN ? OR parent_id IN ?) AND attachments IS NOT NULL", userID, batch, batch).
			Find(&some).Error; err != nil {
			return nil, err
		}
		rows = append(rows, some...)
	}
	return namedFiles(rows, nil), nil
}
