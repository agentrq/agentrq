// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"testing"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addon/addontest"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func dataFileJob(id, user, thing int64, status int16) model.AccountImportJob {
	j := importJob(id, user, status, dbT0)
	j.Kind, j.ThingID, j.Attempts = "team", thing, 1
	return j
}

func withTwoAccounts(t *testing.T, db *gorm.DB) Repository {
	t.Helper()
	r := keptByAddOn(t, db)
	for id, email := range map[int64]string{7: "ada@example.com", 8: "bob@example.com"} {
		if err := (addontest.Accounts{}).Create(db, addon.Account{ID: id, Email: email}); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.AutoMigrate(&model.Preset{}); err != nil {
		t.Fatal(err)
	}
	return r
}

// Of a thing one import is active, whoever asks; one that makes a new thing is
// its account's, and none of them is the account's own.
func TestAccountImportJobs_OfAThing(t *testing.T) {
	forEachImportJobDB(t, func(t *testing.T, db *gorm.DB, _ Repository) {
		ctx, r := context.Background(), withTwoAccounts(t, db)
		create := func(want bool, j model.AccountImportJob) {
			t.Helper()
			if created, err := r.CreateAccountImportJob(ctx, expected(t, r, j)); err != nil || created != want {
				t.Errorf("job %d is stored: %v, %v, want %v", j.ID, created, err, want)
			}
		}
		create(true, dataFileJob(1, 7, 50, model.AccountImportQueued))
		create(false, dataFileJob(2, 8, 50, model.AccountImportQueued))
		create(true, dataFileJob(3, 8, 51, model.AccountImportQueued))
		create(true, dataFileJob(4, 7, 0, model.AccountImportQueued))
		create(false, dataFileJob(5, 7, 0, model.AccountImportQueued))
		create(true, dataFileJob(6, 8, 0, model.AccountImportQueued))
		create(true, importJob(7, 7, model.AccountImportQueued, dbT0))
		// Two servers' at once pass the first look; the index keeps one out.
		if err := db.Create(new(dataFileJob(8, 8, 50, model.AccountImportRunning))).Error; err == nil {
			t.Error("a thing has two active imports")
		}
		if err := db.Create(new(dataFileJob(9, 8, 50, model.AccountImportDone))).Error; err != nil {
			t.Errorf("one that is over: %v", err)
		}
		for of, id := range map[FileOf]int64{
			{UserID: 8, Kind: "team", ThingID: 50}: 9, {UserID: 7, Kind: "team"}: 4, {UserID: 7, Kind: "account"}: 7,
		} {
			if j, err := r.LastAccountImportJob(ctx, of); err != nil || j.ID != id {
				t.Errorf("the last of %+v is %d, %v, want %d", of, j.ID, err, id)
			}
		}
		if times, err := r.AccountImportJobTimes(ctx, FileOf{UserID: 1, Kind: "team", ThingID: 50}, dbT0); err != nil || len(times) != 2 {
			t.Errorf("counted %v, %v", times, err)
		}
	})
}

func TestImportDataFile(t *testing.T) {
	forEachImportJobDB(t, func(t *testing.T, db *gorm.DB, _ Repository) {
		ctx, r := context.Background(), withTwoAccounts(t, db)
		if err := db.Create(new(dataFileJob(1, 7, 50, model.AccountImportRunning))).Error; err != nil {
			t.Fatal(err)
		}
		boom := errors.New("boom")
		write := func(id int64, err error) func(tx Tx) (string, error) {
			return func(tx Tx) (string, error) {
				return "result", errors.Join(tx.Create(&model.Preset{ID: id, UserID: 7, Name: string(rune('a' + id))}).Error, err)
			}
		}
		run := func(id int64, attempts int, userID int64, err error) (string, error) {
			return r.ImportDataFile(ctx, DataFileRun{UserID: userID, JobID: 1, Attempts: attempts, Write: write(id, err)})
		}
		if _, err := run(1, 1, 7, boom); !errors.Is(err, boom) {
			t.Errorf("a write that failed: %v", err)
		}
		if _, err := run(2, 2, 7, nil); !errors.Is(err, errJobTaken) {
			t.Errorf("a job of another claim: %v", err)
		}
		if _, err := run(3, 1, 99, nil); !errors.Is(err, ErrNoAccount) {
			t.Errorf("no account: %v", err)
		}
		if n := countRows(db, &model.Preset{}, "1 = 1"); n != 0 {
			t.Errorf("%d rows of runs that failed", n)
		}
		if kept, err := run(4, 1, 7, nil); err != nil || kept != "" {
			t.Errorf("the run answered %q, %v", kept, err)
		}
		if kept, err := run(5, 1, 7, boom); err != nil || kept != "result" {
			t.Errorf("the run after it answered %q, %v", kept, err)
		}
		if n := countRows(db, &model.AccountImportJob{}, "id = 1 AND status = ?", model.AccountImportRunning); n != 1 || countRows(db, &model.Preset{}, "1 = 1") != 1 {
			t.Error("a run writes once, and leaves the job to its worker")
		}
	})
}

func TestCheckDataFile_WritesNothing(t *testing.T) {
	forEachImportJobDB(t, func(t *testing.T, db *gorm.DB, _ Repository) {
		ctx, r := context.Background(), withTwoAccounts(t, db)
		boom := errors.New("boom")
		for want, userID := range map[error]int64{nil: 7, boom: 7, ErrNoAccount: 99} {
			err := r.CheckDataFile(ctx, userID, func(tx Tx) error {
				if want == boom {
					return boom
				}
				return tx.Create(&model.Preset{ID: 1, UserID: 7, Name: "a"}).Error
			})
			if !errors.Is(err, want) {
				t.Errorf("answered %v, want %v", err, want)
			}
		}
		if n := countRows(db, &model.Preset{}, "1 = 1"); n != 0 {
			t.Errorf("%d rows of a check", n)
		}
	})
}

func TestImportDataFile_CannotRead(t *testing.T) {
	forEachImportJobDB(t, func(t *testing.T, db *gorm.DB, _ Repository) {
		r, boom := withTwoAccounts(t, db), errors.New("boom")
		run := DataFileRun{UserID: 7, JobID: 1, Attempts: 1, Write: func(Tx) (string, error) { return "", errors.New("written") }}
		for _, table := range []string{"account_import_jobs", ""} {
			if err := db.Callback().Query().Before("gorm:query").Register("fail", func(tx *gorm.DB) {
				if table == "" || tx.Statement.Table == table {
					_ = tx.AddError(boom)
				}
			}); err != nil {
				t.Fatal(err)
			}
			if _, err := r.ImportDataFile(context.Background(), run); !errors.Is(err, boom) {
				t.Errorf("answered %v", err)
			}
			_ = db.Callback().Query().Remove("fail")
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := r.CheckDataFile(ctx, 7, func(Tx) error { return nil }); err == nil {
			t.Error("a check with its context over is one")
		}
	})
}
