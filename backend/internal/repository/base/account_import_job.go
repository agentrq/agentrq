// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/accounts"
)

// accountImportClaimTries is how many jobs a claim tries before it gives up
// for now: each one it loses, another instance took first.
const accountImportClaimTries = 5

// errImportFileGone is a job whose file took so long to store that it was, or
// is being, deleted.
const errImportFileGone err = "the import's file took too long to store"

// ExpectImportFile says that a file is about to be stored under key. Unless a
// job names it by until, it is deleted from then on: a server that ends in
// between leaves none behind.
func (r *repository) ExpectImportFile(ctx context.Context, key string, until time.Time) error {
	return keepFiles(r.conn(ctx), until, map[string][]string{model.FileStoreImports: {key}})
}

// CreateAccountImportJob stores a job, whose file ExpectImportFile named,
// holding the account: of two at once one is stored, and of two of one thing of
// an add-on's, by two accounts, too. It answers false, storing nothing, while
// there is one of the same file queued or running. After an ErrCommit it may be
// stored.
func (r *repository) CreateAccountImportJob(ctx context.Context, j model.AccountImportJob) (bool, error) {
	created, written := false, false
	err := r.change(ctx, func(tx *gorm.DB) error {
		if err := accounts.Share(tx); err != nil {
			return err
		}
		if err := r.lockAccount(tx, j.UserID); err != nil {
			return err
		}
		if err := settled(tx, j.UserID); err != nil {
			return err
		}
		active, err := hasAccountImportJob(tx, FileOf{UserID: j.UserID, Kind: j.Kind, ThingID: j.ThingID})
		if err != nil || active {
			return err
		}
		// The index of a thing's active job refuses another account's.
		res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&j)
		if created = res.RowsAffected > 0; res.Error != nil || !created {
			return res.Error
		}
		res = tx.Where("store = ? AND storage_key = ? AND created_at > ?", model.FileStoreImports, j.FileKey, j.CreatedAt).Delete(&model.DeletedFile{})
		if res.Error == nil && res.RowsAffected == 0 {
			return errImportFileGone
		}
		written = res.Error == nil
		return res.Error
	})
	return created && err == nil, r.inDoubt(ctx, err, written)
}

// HasAccountImportJob is whether a file's import is queued or running.
func (r *repository) HasAccountImportJob(ctx context.Context, of FileOf) (bool, error) {
	return hasAccountImportJob(r.conn(ctx), of)
}

func hasAccountImportJob(db *gorm.DB, of FileOf) (bool, error) {
	var ids []int64
	err := of.rows(db.Model(&model.AccountImportJob{})).
		Where("status IN ?", []int16{model.AccountImportQueued, model.AccountImportRunning}).
		Limit(1).Pluck("id", &ids).Error
	return len(ids) > 0, err
}

// LastAccountImportJob is the newest job of a file, without what reads the file, or
// ErrNotFound when there is none.
func (r *repository) LastAccountImportJob(ctx context.Context, of FileOf) (model.AccountImportJob, error) {
	var j model.AccountImportJob
	err := of.rows(r.conn(ctx)).Omit("file_secret").Order("created_at desc, id desc").Take(&j).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.AccountImportJob{}, ErrNotFound
	}
	return j, err
}

// AccountImportJobTimes are when a file's jobs made at since or after were made,
// oldest first.
func (r *repository) AccountImportJobTimes(ctx context.Context, of FileOf, since time.Time) ([]time.Time, error) {
	times := []time.Time{}
	err := of.rows(r.conn(ctx).Model(&model.AccountImportJob{})).Where("created_at >= ?", since).
		Order("created_at asc, id asc").Pluck("created_at", &times).Error
	return times, err
}

// ClaimAccountImportJob takes the oldest job that is queued and due, or running but
// last heard of before staleBefore (its instance died), and marks it running,
// claimed at now, with one more attempt. The update is guarded by the status
// and attempts it read, so of instances claiming at once one wins; the others
// try the next. ok is false when there is none.
func (r *repository) ClaimAccountImportJob(ctx context.Context, now, staleBefore time.Time) (j model.AccountImportJob, ok bool, err error) {
	for range accountImportClaimTries {
		var c model.AccountImportJob
		err := r.conn(ctx).Select("id", "status", "attempts").
			Where("(status = ? AND (claimed_at IS NULL OR claimed_at <= ?)) OR (status = ? AND claimed_at < ?)", model.AccountImportQueued, now, model.AccountImportRunning, staleBefore).
			Order("id asc").Take(&c).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return model.AccountImportJob{}, false, nil
		}
		if err != nil {
			return model.AccountImportJob{}, false, err
		}
		res := r.conn(ctx).Model(&model.AccountImportJob{}).Where("id = ? AND status = ? AND attempts = ?", c.ID, c.Status, c.Attempts).
			Updates(map[string]any{"status": model.AccountImportRunning, "attempts": c.Attempts + 1, "claimed_at": now, "updated_at": now})
		if res.Error != nil {
			return model.AccountImportJob{}, false, res.Error
		}
		if res.RowsAffected == 0 {
			continue
		}
		err = r.conn(ctx).Where("id = ?", c.ID).Take(&j).Error
		return j, err == nil, err
	}
	return model.AccountImportJob{}, false, nil
}

// FinishAccountImportJob ends a job a worker claimed, done or failed, with its
// result, and lists its file, under fileKey, among those to delete. It changes
// nothing, and answers false, when the job is no longer the claim attempts
// names: another instance took it meanwhile. After an ErrCommit it may have
// ended.
func (r *repository) FinishAccountImportJob(ctx context.Context, id int64, attempts int, fileKey string, status int16, result string, now time.Time) (ended bool, err error) {
	err = r.change(ctx, func(tx *gorm.DB) (err error) {
		ended, err = claimedAccountImportJob(tx, id, attempts, map[string]any{"status": status, "file_key": "", "file_secret": nil, "result": result, "finished_at": now, "updated_at": now})
		if err != nil || !ended || fileKey == "" {
			return err
		}
		if err = keepFiles(tx, now, map[string][]string{model.FileStoreImports: {fileKey}}); err != nil {
			ended = false
		}
		return err
	})
	return ended && err == nil, r.inDoubt(ctx, err, ended)
}

// RequeueAccountImportJob puts a job a worker claimed back in the queue, with
// spent of its attempts used up, to be claimed at due or later; false as
// FinishAccountImportJob.
func (r *repository) RequeueAccountImportJob(ctx context.Context, id int64, attempts, spent int, now, due time.Time) (bool, error) {
	return claimedAccountImportJob(r.conn(ctx), id, attempts, map[string]any{"status": model.AccountImportQueued, "attempts": spent, "claimed_at": due, "updated_at": now})
}

// HeartbeatAccountImportJob says the job's instance is still at it, while the
// job is still its claim.
func (r *repository) HeartbeatAccountImportJob(ctx context.Context, id int64, attempts int, now time.Time) error {
	_, err := claimedAccountImportJob(r.conn(ctx), id, attempts, map[string]any{"claimed_at": now})
	return err
}

// claimedAccountImportJob writes set on a job still running under the claim
// attempts names.
func claimedAccountImportJob(db *gorm.DB, id int64, attempts int, set map[string]any) (bool, error) {
	res := db.Model(&model.AccountImportJob{}).Where("id = ? AND status = ? AND attempts = ?", id, model.AccountImportRunning, attempts).Updates(set)
	return res.RowsAffected > 0, res.Error
}
