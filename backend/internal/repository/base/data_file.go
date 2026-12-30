// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/accounts"
)

// FileOf is what a data file is of: the account UserID, or, of an add-on's
// kind, its thing ThingID, whichever account asks. An import that makes a new
// thing has none, and is the account's.
type FileOf struct {
	UserID  int64
	Kind    string
	ThingID int64
}

// rows are the rows of db about the file.
func (o FileOf) rows(db *gorm.DB) *gorm.DB {
	db = db.Where("kind = ? AND thing_id = ?", o.Kind, o.ThingID)
	if o.ThingID == 0 {
		return db.Where("user_id = ?", o.UserID)
	}
	return db
}

// DataFileRun is a claimed job of an add-on's file being written.
type DataFileRun struct {
	UserID   int64
	JobID    int64
	Attempts int
	// Write writes the file and answers what is kept on the job.
	Write func(tx Tx) (result string, err error)
}

// errJobTaken rolls back a run whose job another instance took meanwhile.
const errJobTaken err = "the import was taken by another instance"

// CheckDataFile runs check in a transaction that holds the account as
// ImportDataFile's does, and rolls it back.
func (r *repository) CheckDataFile(ctx context.Context, userID int64, check func(tx Tx) error) error {
	err := r.change(ctx, func(tx *gorm.DB) error {
		if err := r.holdAccount(tx, userID); err != nil {
			return err
		}
		if err := check(tx); err != nil {
			return err
		}
		return errRolledBack
	})
	if errors.Is(err, errRolledBack) {
		return nil
	}
	return err
}

// ImportDataFile runs run.Write in one transaction with what it answers kept on
// the job, still running: the job's row says that it was written. Of one that
// says so already, it writes nothing and answers what was kept.
func (r *repository) ImportDataFile(ctx context.Context, run DataFileRun) (kept string, err error) {
	written := false
	err = r.change(ctx, func(tx *gorm.DB) error {
		var results []string
		if err := tx.Model(&model.AccountImportJob{}).Where("id = ?", run.JobID).Pluck("COALESCE(result, '')", &results).Error; err != nil {
			return err
		}
		if len(results) > 0 && results[0] != "" {
			kept = results[0]
			return nil
		}
		if err := r.holdAccount(tx, run.UserID); err != nil {
			return err
		}
		result, err := run.Write(tx)
		if err != nil {
			return err
		}
		// Last, as the job's heartbeat waits for it from here on.
		mine, err := claimedAccountImportJob(tx, run.JobID, run.Attempts, map[string]any{"result": result})
		if err == nil && !mine {
			err = errJobTaken
		}
		written = err == nil
		return err
	})
	return kept, r.inDoubt(ctx, err, written)
}

// holdAccount holds the account until tx ends: it is not deleted meanwhile.
// ErrNoAccount when there is none.
func (r *repository) holdAccount(tx *gorm.DB, userID int64) error {
	if err := accounts.Share(tx); err != nil {
		return err
	}
	return r.lockAccount(tx, userID)
}
