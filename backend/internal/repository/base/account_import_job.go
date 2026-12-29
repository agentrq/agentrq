// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// accountImportClaimTries is how many jobs a claim tries before it gives up
// for now: each one it loses, another instance took first.
const accountImportClaimTries = 5

// CreateAccountImportJob stores a job, its file with it.
func (r *repository) CreateAccountImportJob(ctx context.Context, j model.AccountImportJob) error {
	return r.conn(ctx).Create(&j).Error
}

// DeleteAccountImportJob removes a job.
func (r *repository) DeleteAccountImportJob(ctx context.Context, id int64) error {
	return r.conn(ctx).Where("id = ?", id).Delete(&model.AccountImportJob{}).Error
}

// ActiveAccountImportJobs are the ids of an account's jobs that are queued or
// running, smallest first.
func (r *repository) ActiveAccountImportJobs(ctx context.Context, userID int64) ([]int64, error) {
	ids := []int64{}
	err := r.conn(ctx).Model(&model.AccountImportJob{}).
		Where("user_id = ? AND status IN ?", userID, []int16{model.AccountImportQueued, model.AccountImportRunning}).
		Order("id asc").Pluck("id", &ids).Error
	return ids, err
}

// LastAccountImportJob is an account's newest job, without its file, or
// ErrNotFound when it has none.
func (r *repository) LastAccountImportJob(ctx context.Context, userID int64) (model.AccountImportJob, error) {
	var j model.AccountImportJob
	err := r.conn(ctx).Omit("file").Where("user_id = ?", userID).Order("created_at desc, id desc").Take(&j).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.AccountImportJob{}, ErrNotFound
	}
	return j, err
}

// AccountImportJobTimes are when an account's jobs made at since or after were
// made, oldest first.
func (r *repository) AccountImportJobTimes(ctx context.Context, userID int64, since time.Time) ([]time.Time, error) {
	times := []time.Time{}
	err := r.conn(ctx).Model(&model.AccountImportJob{}).Where("user_id = ? AND created_at >= ?", userID, since).
		Order("created_at asc, id asc").Pluck("created_at", &times).Error
	return times, err
}

// ClaimAccountImportJob takes the oldest job that is queued, or running but
// last heard of before staleBefore (its instance died), and marks it running,
// claimed at now, with one more attempt. The update is guarded by the status
// and attempts it read, so of instances claiming at once one wins; the others
// try the next. The job comes with its file; ok is false when there is none.
func (r *repository) ClaimAccountImportJob(ctx context.Context, now, staleBefore time.Time) (j model.AccountImportJob, ok bool, err error) {
	for range accountImportClaimTries {
		var c model.AccountImportJob
		err := r.conn(ctx).Select("id", "status", "attempts").
			Where("status = ? OR (status = ? AND claimed_at < ?)", model.AccountImportQueued, model.AccountImportRunning, staleBefore).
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
// result, and drops its file. It changes nothing, and answers false, when the job is no
// longer the claim attempts names: another instance took it meanwhile.
func (r *repository) FinishAccountImportJob(ctx context.Context, id int64, attempts int, status int16, result string, now time.Time) (bool, error) {
	return r.claimedAccountImportJob(ctx, id, attempts, map[string]any{"status": status, "file": nil, "result": result, "finished_at": now, "updated_at": now})
}

// RequeueAccountImportJob puts a job a worker claimed back in the queue, for
// another attempt; false as FinishAccountImportJob.
func (r *repository) RequeueAccountImportJob(ctx context.Context, id int64, attempts int, now time.Time) (bool, error) {
	return r.claimedAccountImportJob(ctx, id, attempts, map[string]any{"status": model.AccountImportQueued, "updated_at": now})
}

// HeartbeatAccountImportJob says the job's instance is still at it, while the
// job is still its claim.
func (r *repository) HeartbeatAccountImportJob(ctx context.Context, id int64, attempts int, now time.Time) error {
	_, err := r.claimedAccountImportJob(ctx, id, attempts, map[string]any{"claimed_at": now})
	return err
}

// claimedAccountImportJob writes set on a job still running under the claim
// attempts names.
func (r *repository) claimedAccountImportJob(ctx context.Context, id int64, attempts int, set map[string]any) (bool, error) {
	res := r.conn(ctx).Model(&model.AccountImportJob{}).Where("id = ? AND status = ? AND attempts = ?", id, model.AccountImportRunning, attempts).Updates(set)
	return res.RowsAffected > 0, res.Error
}
