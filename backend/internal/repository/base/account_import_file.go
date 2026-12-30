// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"iter"
	"math/rand/v2"
	"slices"
	"time"

	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

const (
	// ErrImportFileTaken is a file another claim has meanwhile, or none.
	ErrImportFileTaken err = "the import's file is no longer this claim's"
	// ErrImportFileHere is a file whose doc has one of its name, or no room.
	ErrImportFileHere err = "the doc takes no such file"
	// errStoredFileGone is a file that took so long to store that it was, or is
	// being, deleted.
	errStoredFileGone err = "the file took too long to store"
)

// Where the files of a task or a message, and of a Pano doc, are stored.
const (
	FileStoreAttachments = model.FileStoreAttachments
	FileStorePano        = model.FileStorePano
)

// importFileClaims is how many files that are due a claim picks from, so that
// servers claiming at once seldom want the same one.
const importFileClaims = 20

// ImportedFile is a file fetched and stored under Key of Store, to be added to
// what File says it is of.
type ImportedFile struct {
	File model.AccountImportFile
	// Attachment is the entry a task or a message gets, as JSON; Pano is a
	// doc's.
	Attachment datatypes.JSON
	Pano       *model.PanoFile
	// PanoMost is how many files a doc may have.
	PanoMost int
	Store    string
	Key      string
	Size     int64
}

// messageTime is t as model.AccountImportMessageKey has it.
func messageTime(t time.Time) int64 { return t.UnixMilli() }

// MessageKey is what names a message of a file, made at at in task, the first
// of those alike.
func MessageKey(taskID int64, at time.Time, text string) model.AccountImportMessageKey {
	return model.AccountImportMessageKey{TaskID: taskID, Text: sha256.Sum256([]byte(text)), At: messageTime(at)}
}

// accountImportFilesHere reads what of the files ids has something for is here.
func accountImportFilesHere(db *gorm.DB, userID int64, ids AccountImportIDs, state model.AccountImportState) (model.AccountImportFilesHere, error) {
	out := model.AccountImportFilesHere{Tasks: map[int64][]string{}, Messages: map[model.AccountImportMessageKey]model.AccountImportMessageHere{}, Docs: map[int64][]string{}, Known: map[model.AccountImportFileKey]int16{}}
	mine := func(all []int64, held map[int64]model.AccountImportHeld) []int64 {
		return slices.DeleteFunc(slices.Clone(all), func(id int64) bool { return !held[id].Mine })
	}
	of := map[int64]bool{}
	for k := range ids.FileMessages {
		of[k.TaskID] = state.Tasks[k.TaskID].Mine
	}
	var talks []int64
	for id, here := range of {
		if here {
			talks = append(talks, id)
		}
	}
	slices.Sort(talks)
	tasks, docs := mine(ids.FileTasks, state.Tasks), mine(ids.FileDocs, state.PanoDocs)
	for chunk := range slices.Chunk(tasks, accountImportBatch) {
		var rows []model.Task
		if err := db.Select("id", "attachments").Where("user_id = ? AND id IN ?", userID, chunk).Find(&rows).Error; err != nil {
			return out, err
		}
		for _, t := range rows {
			out.Tasks[t.ID] = attachmentNames(t.Attachments)
		}
	}
	for chunk := range slices.Chunk(docs, accountImportBatch) {
		var rows []model.PanoFile
		if err := db.Select("doc_id", "filename").Where("doc_id IN ?", chunk).Find(&rows).Error; err != nil {
			return out, err
		}
		for _, id := range chunk {
			out.Docs[id] = nil
		}
		for _, f := range rows {
			out.Docs[f.DocID] = append(out.Docs[f.DocID], f.Filename)
		}
	}
	for chunk := range slices.Chunk(talks, accountImportBatch) {
		if err := importMessagesHere(db, userID, chunk, ids.FileMessages, out.Messages); err != nil {
			return out, err
		}
	}
	known := func(column string, ids []int64) error {
		for chunk := range slices.Chunk(ids, accountImportBatch) {
			var rows []model.AccountImportFile
			err := db.Select("task_id", "message_id", "doc_id", "source_id", "status").
				Where("user_id = ? AND ? IN ?", userID, clause.Column{Name: column}, chunk).Find(&rows).Error
			if err != nil {
				return err
			}
			for _, f := range rows {
				out.Known[model.AccountImportFileKey{TaskID: f.TaskID, MessageID: f.MessageID, DocID: f.DocID, SourceID: f.SourceID}] = f.Status
			}
		}
		return nil
	}
	both := slices.Concat(tasks, talks)
	slices.Sort(both)
	return out, errors.Join(known("task_id", slices.Compact(both)), known("doc_id", docs))
}

// importMessagesHere reads into here those of want that tasks have. It reads
// the text only of messages made at the time of one.
func importMessagesHere(db *gorm.DB, userID int64, tasks []int64, want map[model.AccountImportMessageKey]bool, here map[model.AccountImportMessageKey]model.AccountImportMessageHere) error {
	type moment struct{ task, at int64 }
	moments := map[moment]bool{}
	for k := range want {
		moments[moment{k.TaskID, k.At}] = true
	}
	// Postgres keeps microseconds, and may round to the next millisecond.
	near := func(m model.Message) (at []int64) {
		for _, d := range []int64{0, -1, 1} {
			if t := messageTime(m.CreatedAt) + d; moments[moment{m.TaskID, t}] {
				at = append(at, t)
			}
		}
		return at
	}
	alike := map[model.AccountImportMessageKey]int{}
	var ids []int64
	rows, err := db.Model(&model.Message{}).Select("id", "task_id", "created_at").Where("user_id = ? AND task_id IN ?", userID, tasks).Order("id asc").Rows()
	if err != nil {
		return err
	}
	for rows.Next() {
		var m model.Message
		if err := db.ScanRows(rows, &m); err != nil {
			return errors.Join(err, rows.Close())
		}
		if len(near(m)) > 0 {
			ids = append(ids, m.ID)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for chunk := range slices.Chunk(ids, accountImportBatch) {
		var found []model.Message
		if err := db.Select("id", "task_id", "created_at", "text", "attachments").Where("id IN ?", chunk).Order("id asc").Find(&found).Error; err != nil {
			return err
		}
		for _, m := range found {
			k := MessageKey(m.TaskID, m.CreatedAt, m.Text)
			for _, k.At = range near(m) {
				k.Nth = 0
				first := k
				if k.Nth = alike[first]; want[k] {
					alike[first]++
					here[k] = model.AccountImportMessageHere{ID: m.ID, Files: attachmentNames(m.Attachments)}
					break
				}
			}
		}
	}
	return nil
}

// attachmentNames are the names of a row's attachments.
func attachmentNames(raw datatypes.JSON) []string {
	var atts []struct {
		Filename string `json:"filename"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &atts) != nil {
		return nil
	}
	out := make([]string, len(atts))
	for i, a := range atts {
		out[i] = a.Filename
	}
	return out
}

// waitForFiles stores files to be fetched. One that failed before, or was
// another account's, starts anew.
func waitForFiles(tx *gorm.DB, files iter.Seq[model.AccountImportFile]) error {
	return createInBatches(tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "task_id"}, {Name: "message_id"}, {Name: "doc_id"}, {Name: "source_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"id", "user_id", "job_id", "created_at", "link", "host", "name", "mime_type", "size", "status", "reason", "attempts", "due_at", "ended_at"}),
		Where:     clause.Where{Exprs: []clause.Expression{gorm.Expr("account_import_files.status = ? OR account_import_files.user_id <> excluded.user_id", model.AccountImportFileFailed)}},
	}).Session(&gorm.Session{}), files)
}

// ClaimAccountImportFile takes a file that is due, with one more attempt, for
// whoever calls until then. ok is false when there is none.
func (r *repository) ClaimAccountImportFile(ctx context.Context, now, until time.Time) (f model.AccountImportFile, ok bool, err error) {
	var due []model.AccountImportFile
	err = r.conn(ctx).Select("id", "attempts").Where("status = ? AND due_at <= ?", model.AccountImportFileWaiting, now).
		Order("due_at asc, id asc").Limit(importFileClaims).Find(&due).Error
	if err != nil {
		return f, false, err
	}
	rand.Shuffle(len(due), func(i, j int) { due[i], due[j] = due[j], due[i] })
	for _, d := range due {
		took, err := claimedImportFile(r.conn(ctx), d.ID, d.Attempts, map[string]any{"attempts": d.Attempts + 1, "due_at": until})
		if err != nil {
			return f, false, err
		}
		if took {
			err = r.conn(ctx).Where("id = ?", d.ID).Take(&f).Error
			return f, err == nil, err
		}
	}
	return f, false, nil
}

// PostponeAccountImportFile has a claimed file, with spent of its attempts used
// up, claimed again at due or later; false when it is no longer that claim's.
func (r *repository) PostponeAccountImportFile(ctx context.Context, id int64, attempts, spent int, due time.Time) (bool, error) {
	return claimedImportFile(r.conn(ctx), id, attempts, map[string]any{"attempts": spent, "due_at": due})
}

// FailAccountImportFile gives a claimed file up for reason, and forgets its
// link; false as PostponeAccountImportFile.
func (r *repository) FailAccountImportFile(ctx context.Context, id int64, attempts int, reason string, now time.Time) (bool, error) {
	return claimedImportFile(r.conn(ctx), id, attempts, map[string]any{"status": model.AccountImportFileFailed, "reason": reason, "link": "", "ended_at": now})
}

func claimedImportFile(db *gorm.DB, id int64, attempts int, set map[string]any) (bool, error) {
	res := db.Model(&model.AccountImportFile{}).Where("id = ? AND status = ? AND attempts = ?", id, model.AccountImportFileWaiting, attempts).Updates(set)
	return res.RowsAffected > 0, res.Error
}

// ExpectFile says that a file is about to be stored under key of store. Unless
// its row is written by until, it is deleted from then on.
func (r *repository) ExpectFile(ctx context.Context, store, key string, until time.Time) error {
	return keepFiles(r.conn(ctx), until, map[string][]string{store: {key}})
}

// TaskWorkspace is the workspace one of an account's tasks is in, its ids alone.
func (r *repository) TaskWorkspace(ctx context.Context, taskID, userID int64) (model.Workspace, error) {
	var w model.Workspace
	in := r.conn(ctx).Model(&model.Task{}).Select("workspace_id").Where("id = ? AND user_id = ?", taskID, userID)
	err := r.conn(ctx).Select("id", "fork_of_id").Where("id = (?) AND user_id = ?", in, userID).Take(&w).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return w, ErrNotFound
	}
	return w, err
}

// AddImportedFile adds a stored file, which ExpectFile named, to its task,
// message or doc, beside what is there, and ends its claim. Neither what it is
// added to nor its dates change otherwise. ErrImportFileTaken when the claim is
// over, ErrNotFound when what it was of is gone, and ErrImportFileHere when the
// doc takes no such file.
func (r *repository) AddImportedFile(ctx context.Context, in ImportedFile, now time.Time) error {
	var written bool
	err := r.change(ctx, func(tx *gorm.DB) error {
		f := in.File
		ok, err := claimedImportFile(tx, f.ID, f.Attempts, map[string]any{"status": model.AccountImportFileDone, "link": "", "name": "", "size": in.Size, "ended_at": now})
		if err != nil {
			return err
		}
		if !ok {
			return ErrImportFileTaken
		}
		res := tx.Where("store = ? AND storage_key = ? AND created_at > ?", in.Store, in.Key, now).Delete(&model.DeletedFile{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return errStoredFileGone
		}
		switch {
		case f.DocID != 0:
			err = addImportedPanoFile(tx, f.UserID, *in.Pano, in.PanoMost, now)
		case f.MessageID != 0:
			err = appendAttachment(tx.Model(&model.Message{}).Where("id = ? AND task_id = ? AND user_id = ?", f.MessageID, f.TaskID, f.UserID), in.Attachment)
		default:
			err = appendAttachment(tx.Model(&model.Task{}).Where("id = ? AND user_id = ?", f.TaskID, f.UserID), in.Attachment)
		}
		written = err == nil
		return err
	})
	return r.inDoubt(ctx, err, written)
}

func addImportedPanoFile(tx *gorm.DB, userID int64, f model.PanoFile, most int, now time.Time) error {
	var doc model.PanoDoc
	// Held, so that of two files at once the second sees the first.
	err := tx.Clauses(clause.Locking{Strength: "NO KEY UPDATE"}).Select("id").Where("id = ? AND user_id = ? AND expires_at > ?", f.DocID, userID, now).Take(&doc).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	var names []string
	if err := tx.Model(&model.PanoFile{}).Where("doc_id = ?", f.DocID).Pluck("filename", &names).Error; err != nil {
		return err
	}
	// A link names one file: which, with two of a name, nobody could say.
	if len(names) >= most || f.Linked && slices.Contains(names, f.Filename) {
		return ErrImportFileHere
	}
	return tx.Create(&f).Error
}

// appendAttachment adds att to the attachments of the one row of q.
func appendAttachment(q *gorm.DB, att datatypes.JSON) error {
	q = q.Session(&gorm.Session{})
	var rows []datatypes.JSON
	if err := q.Clauses(clause.Locking{Strength: "NO KEY UPDATE"}).Limit(1).Pluck("attachments", &rows).Error; err != nil {
		return err
	}
	if len(rows) == 0 {
		return ErrNotFound
	}
	var atts []json.RawMessage
	if len(rows[0]) > 0 {
		if err := json.Unmarshal(rows[0], &atts); err != nil {
			return err
		}
	}
	all, err := json.Marshal(append(atts, json.RawMessage(att)))
	if err != nil {
		return err
	}
	// Not Updates: the row was not touched, only completed.
	return q.UpdateColumn("attachments", datatypes.JSON(all)).Error
}

// AccountImportFilesSize is how many bytes of files were added to an account at
// since or after.
func (r *repository) AccountImportFilesSize(ctx context.Context, userID int64, since time.Time) (int64, error) {
	var size int64
	err := r.conn(ctx).Model(&model.AccountImportFile{}).Where("user_id = ? AND ended_at >= ? AND status = ?", userID, since, model.AccountImportFileDone).
		Select("COALESCE(SUM(size), 0)").Scan(&size).Error
	return size, err
}

// CountAccountImportFiles counts a job's files.
func (r *repository) CountAccountImportFiles(ctx context.Context, jobID int64) ([]model.AccountImportFileCount, error) {
	var out []model.AccountImportFileCount
	err := r.conn(ctx).Model(&model.AccountImportFile{}).Where("job_id = ?", jobID).
		Select("status", "reason", "COUNT(*) AS files").Group("status, reason").Order("status asc, reason asc").Scan(&out).Error
	return out, err
}

// EndAccountImportFiles marks a job's files as ended once none is waiting. It
// answers true to one caller alone, with whose the job is.
func (r *repository) EndAccountImportFiles(ctx context.Context, jobID int64, now time.Time) (j model.AccountImportJob, last bool, err error) {
	waiting := r.conn(ctx).Model(&model.AccountImportFile{}).Select("1").Where("job_id = ? AND status = ?", jobID, model.AccountImportFileWaiting)
	res := r.conn(ctx).Model(&model.AccountImportJob{}).Where("id = ? AND files_ended_at IS NULL AND NOT EXISTS (?)", jobID, waiting).
		UpdateColumn("files_ended_at", now)
	if res.Error != nil || res.RowsAffected == 0 {
		return j, false, res.Error
	}
	err = r.conn(ctx).Select("id", "user_id", "by_user_id").Where("id = ?", jobID).Take(&j).Error
	return j, err == nil, err
}

// ForgetFailedImportFiles drops the files given up before then.
func (r *repository) ForgetFailedImportFiles(ctx context.Context, before time.Time) error {
	return r.conn(ctx).Where("status = ? AND ended_at < ?", model.AccountImportFileFailed, before).Delete(&model.AccountImportFile{}).Error
}
