// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"regexp"
	"slices"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// taskFileAddress is a task's file in a text: its public link, on this server
// or a bucket, or the API's own path to it. The one group that matched is the
// task.
var taskFileAddress = regexp.MustCompile(`/(?:w-[0-9A-Za-z]{11}/([0-9A-Za-z]{11})/|tasks/([0-9A-Za-z]{11})/attachments/)[0-9A-Za-z]`)

// ListPanoDocVersions returns the id and version of every account's docs.
func (r *repository) ListPanoDocVersions(ctx context.Context) ([]model.PanoDoc, error) {
	var docs []model.PanoDoc
	err := r.conn(ctx).Select("id", "version").Find(&docs).Error
	return docs, err
}

// ListTasksShownInDocs returns the tasks whose files the docs show by their
// address, once for a doc and with the account each task is of: a doc may show
// another account's.
func (r *repository) ListTasksShownInDocs(ctx context.Context, docIDs []int64) ([]model.ShownTask, error) {
	var docs []model.PanoDoc
	if err := r.conn(ctx).Select("id", "markdown").Where("id IN ?", docIDs).
		Where("markdown LIKE ? OR markdown LIKE ?", "%/w-%", "%/attachments/%").Find(&docs).Error; err != nil {
		return nil, err
	}
	var shown []model.ShownTask
	var ids []int64
	for _, d := range docs {
		for _, m := range taskFileAddress.FindAllStringSubmatch(d.Markdown, -1) {
			s := model.ShownTask{DocID: d.ID, TaskID: monoflake.IDFromBase62(m[1] + m[2]).Int64()}
			if !slices.Contains(shown, s) {
				shown, ids = append(shown, s), append(ids, s.TaskID)
			}
		}
	}
	owners := map[int64]int64{}
	for some := range slices.Chunk(ids, fileNamerBatch) {
		var tasks []model.Task
		if err := r.conn(ctx).Select("id", "user_id").Where("id IN ?", some).Find(&tasks).Error; err != nil {
			return nil, err
		}
		for _, t := range tasks {
			owners[t.ID] = t.UserID
		}
	}
	out := shown[:0]
	for _, s := range shown {
		// One that is gone never comes back.
		if s.UserID = owners[s.TaskID]; s.UserID != 0 {
			out = append(out, s)
		}
	}
	return out, nil
}
