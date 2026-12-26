// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"regexp"

	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// taskFileAddress is a task's file in a text: its public link, on this server
// or a bucket, or the API's own path to it. The one group matched is the task.
var taskFileAddress = regexp.MustCompile(`/(?:w-[0-9A-Za-z]{11}/([0-9A-Za-z]{11})/|tasks/([0-9A-Za-z]{11})/attachments/)[0-9A-Za-z]`)

// ListTasksOfLinkedFiles returns the tasks whose files the account shows by
// their address elsewhere: in a doc or its comments, or in a task that is not
// finished. Each once, of any account, as the address says no more.
func (r *repository) ListTasksOfLinkedFiles(ctx context.Context, userID int64) ([]int64, error) {
	db := r.conn(ctx)
	docs := db.Model(&model.PanoDoc{}).Select("id").Where("user_id = ?", userID)
	open := db.Model(&model.Task{}).Select("id").Where("user_id = ? AND status NOT IN ?", userID, finishedStatuses)
	public, api := "%/w-%", "%/attachments/%"
	seen := map[int64]bool{}
	var ids []int64
	for _, texts := range []*gorm.DB{
		db.Model(&model.PanoDoc{}).Select("markdown").Where("id IN (?)", docs).Where("markdown LIKE ? OR markdown LIKE ?", public, api),
		db.Model(&model.PanoComment{}).Select("body").Where("doc_id IN (?)", docs).Where("body LIKE ? OR body LIKE ?", public, api),
		db.Model(&model.Task{}).Select("body").Where("id IN (?)", open).Where("body LIKE ? OR body LIKE ?", public, api),
		db.Model(&model.Message{}).Select("text").Where("task_id IN (?)", open).Where("text LIKE ? OR text LIKE ?", public, api),
	} {
		var found []string
		if err := texts.Scan(&found).Error; err != nil {
			return nil, err
		}
		for _, text := range found {
			for _, m := range taskFileAddress.FindAllStringSubmatch(text, -1) {
				if id := monoflake.IDFromBase62(m[1] + m[2]).Int64(); !seen[id] {
					seen[id] = true
					ids = append(ids, id)
				}
			}
		}
	}
	return ids, nil
}
