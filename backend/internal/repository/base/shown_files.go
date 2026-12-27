// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// taskFileAddress is a task's file in a text: its public link, on this server
// or a bucket, or the API's own path to it.
var taskFileAddress = regexp.MustCompile(`/(?:w-[0-9A-Za-z]{11}/([0-9A-Za-z]{11})/|tasks/([0-9A-Za-z]{11})/attachments/)([0-9A-Za-z_-]+)`)

// GetPanoDocsStamp returns the stamp of every account's docs.
func (r *repository) GetPanoDocsStamp(ctx context.Context) (model.DocsStamp, error) {
	var stamp model.DocsStamp
	if err := r.conn(ctx).Model(&model.PanoDoc{}).
		Select("COUNT(*) AS docs, CAST(COALESCE(SUM(version), 0) AS BIGINT) AS versions, COALESCE(MAX(id), 0) AS last_doc").
		Take(&stamp).Error; err != nil {
		return stamp, err
	}
	err := r.conn(ctx).Model(&model.PanoComment{}).
		Select("COUNT(*) AS comments, COALESCE(MAX(id), 0) AS last_comment").
		Take(&stamp).Error
	return stamp, err
}

// ListPanoDocVersions returns the version of every account's docs.
func (r *repository) ListPanoDocVersions(ctx context.Context) ([]model.DocVersion, error) {
	var docs, comments []model.DocVersion
	if err := r.conn(ctx).Model(&model.PanoDoc{}).Select("id", "version").Find(&docs).Error; err != nil {
		return nil, err
	}
	if err := r.conn(ctx).Model(&model.PanoComment{}).Select("doc_id AS id, COUNT(*) AS comments").Group("doc_id").Find(&comments).Error; err != nil {
		return nil, err
	}
	number := make(map[int64]int64, len(comments))
	for _, c := range comments {
		number[c.ID] = c.Comments
	}
	for i := range docs {
		docs[i].Comments = number[docs[i].ID]
	}
	return docs, nil
}

// ListFilesShownInDocs returns the tasks' files the docs and their comments
// show by their address, each once for a doc.
func (r *repository) ListFilesShownInDocs(ctx context.Context, docIDs []int64) ([]model.ShownFile, error) {
	var docs []model.PanoDoc
	if err := r.conn(ctx).Select("id", "markdown").Where("id IN ?", docIDs).
		Where("markdown LIKE ? OR markdown LIKE ?", "%/w-%", "%/attachments/%").Find(&docs).Error; err != nil {
		return nil, err
	}
	var comments []model.PanoComment
	if err := r.conn(ctx).Select("doc_id", "body").Where("doc_id IN ?", docIDs).
		Where("body LIKE ? OR body LIKE ?", "%/w-%", "%/attachments/%").Find(&comments).Error; err != nil {
		return nil, err
	}
	seen := map[model.ShownFile]bool{}
	var out []model.ShownFile
	add := func(docID int64, text string) {
		for _, m := range taskFileAddress.FindAllStringSubmatch(text, -1) {
			f := model.ShownFile{DocID: docID, TaskID: monoflake.IDFromBase62(m[1] + m[2]).Int64(), ID: m[3]}
			if !seen[f] {
				f.ID = strings.Clone(f.ID) // or the whole text is kept with it
				seen[f] = true
				out = append(out, f)
			}
		}
	}
	for _, d := range docs {
		add(d.ID, d.Markdown)
	}
	for _, c := range comments {
		add(c.DocID, c.Body)
	}
	return out, nil
}

// ListTaskOwners returns the account of each of the tasks that is still there.
func (r *repository) ListTaskOwners(ctx context.Context, ids []int64) (map[int64]int64, error) {
	owners := make(map[int64]int64, len(ids))
	for some := range slices.Chunk(ids, fileNamerBatch) {
		var tasks []model.Task
		if err := r.conn(ctx).Select("id", "user_id").Where("id IN ?", some).Find(&tasks).Error; err != nil {
			return nil, err
		}
		for _, t := range tasks {
			owners[t.ID] = t.UserID
		}
	}
	return owners, nil
}
