// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"html"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// taskAddress is a task in a text, by any page of the app it opens on, or a
// file of one: its public link, on this server or a bucket, or the API's own
// path to it.
var taskAddress = regexp.MustCompile(`/w-[0-9A-Za-z]{11}/([0-9A-Za-z]{11})/([0-9A-Za-z_-]+)` +
	`|/(?:tasks(?:/[a-z-]+/[0-9A-Za-z]{11})?|chat(?:/[0-9A-Za-z]{11})?)/([0-9A-Za-z]{11})(?:/attachments/([0-9A-Za-z_-]+))?`)

// unescaped is text with every character written as itself that it may write
// in another way and the reader's browser, or a bucket, still finds: as its
// HTML code, after Markdown's backslash, or as its code in an address. A loop,
// as a pattern makes the first look at many docs several times as long.
func unescaped(text string) string {
	text = html.UnescapeString(text)
	if !strings.ContainsAny(text, `\%`) {
		return text
	}
	var b strings.Builder
	b.Grow(len(text))
	for i := 0; i < len(text); i++ {
		c := text[i]
		if c == '\\' && i+1 < len(text) && text[i+1] > ' ' && text[i+1] < 0x7f && !isAlphanumeric(text[i+1]) {
			i++
			c = text[i]
		} else if c == '%' && i+2 < len(text) {
			if code, err := strconv.ParseUint(text[i+1:i+3], 16, 8); err == nil && code > ' ' && code < 0x7f {
				i += 2
				c = byte(code)
			}
		}
		b.WriteByte(c)
	}
	return b.String()
}

func isAlphanumeric(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

// naming are the rows whose text in column may hold a taskAddress. None of the
// words can be written with an escape but by letters nobody escapes.
func naming(q *gorm.DB, column string) *gorm.DB {
	col := clause.Column{Name: column}
	return q.Where(clause.Or(clause.Like{Column: col, Value: "%artifacts%"}, clause.Like{Column: col, Value: "%tasks%"}, clause.Like{Column: col, Value: "%chat%"}))
}

// GetPanoDocsStamp returns the stamp of every account's docs.
func (r *repository) GetPanoDocsStamp(ctx context.Context) (model.DocsStamp, error) {
	return docsStamp(r.conn(ctx))
}

func docsStamp(db *gorm.DB) (model.DocsStamp, error) {
	var stamp model.DocsStamp
	if err := db.Model(&model.PanoDoc{}).
		Select("COUNT(*) AS docs, CAST(COALESCE(SUM(version), 0) AS BIGINT) AS versions, CAST(COALESCE(SUM(id % 2147483647), 0) AS BIGINT) AS ids").
		Take(&stamp).Error; err != nil {
		return stamp, err
	}
	err := db.Model(&model.PanoComment{}).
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

// ListFilesShownInDocs returns the tasks the docs and their comments link to,
// as a file with no id, and the tasks' files they show by their address, as it is or with characters escaped, each once for a
// doc.
func (r *repository) ListFilesShownInDocs(ctx context.Context, docIDs []int64) ([]model.ShownFile, error) {
	var docs []model.PanoDoc
	if err := naming(r.conn(ctx).Select("id", "markdown").Where("id IN ?", docIDs), "markdown").Find(&docs).Error; err != nil {
		return nil, err
	}
	var comments []model.PanoComment
	if err := naming(r.conn(ctx).Select("doc_id", "body").Where("doc_id IN ?", docIDs), "body").Find(&comments).Error; err != nil {
		return nil, err
	}
	seen := map[model.ShownFile]bool{}
	var out []model.ShownFile
	find := func(docID int64, text string) {
		for _, m := range taskAddress.FindAllStringSubmatch(text, -1) {
			f := model.ShownFile{DocID: docID, TaskID: monoflake.IDFromBase62(m[1] + m[3]).Int64(), ID: m[2] + m[4]}
			if !seen[f] {
				f.ID = strings.Clone(f.ID) // or the whole text is kept with it
				seen[f] = true
				out = append(out, f)
			}
		}
	}
	add := func(docID int64, text string) {
		find(docID, text)
		if plain := unescaped(text); plain != text {
			find(docID, plain)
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
