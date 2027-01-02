// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addon/addontest"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func forEachImportJobDB(t *testing.T, fn func(t *testing.T, db *gorm.DB, r Repository)) {
	t.Helper()
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		if err := db.AutoMigrate(&model.AccountImportJob{}, &model.DeletedFile{}, &model.AccountMove{}); err != nil {
			t.Fatal(err)
		}
		fn(t, db, r)
	})
}

func importKey(id int64) string { return fmt.Sprintf("key-%d", id) }

// expected is importJob with its file on its way, as the controller stores one.
func expected(t *testing.T, r Repository, j model.AccountImportJob) model.AccountImportJob {
	t.Helper()
	if err := r.ExpectImportFile(context.Background(), j.FileKey, j.CreatedAt.Add(time.Hour)); err != nil {
		t.Error(err)
	}
	return j
}

func importJob(id, user int64, status int16, at time.Time) model.AccountImportJob {
	return model.AccountImportJob{ID: id, Kind: "account", UserID: user, ByUserID: 9, Status: status, FileKey: importKey(id), FileSecret: []byte("secret"), FileSize: 4, FileSum: "sum", CreatedAt: at, UpdatedAt: at}
}

func TestAccountImportJobs_ALifeOfOne(t *testing.T) {
	forEachImportJobDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx, stale := context.Background(), dbT0.Add(-5*time.Minute)
		if _, err := r.LastAccountImportJob(ctx, FileOf{UserID: 1, Kind: "account"}); !errors.Is(err, ErrNotFound) {
			t.Errorf("the last job of none: %v", err)
		}
		if _, ok, err := r.ClaimAccountImportJob(ctx, dbT0, stale); ok || err != nil {
			t.Errorf("claimed one of none: %v, %v", ok, err)
		}
		for _, j := range []model.AccountImportJob{
			importJob(1, 1, model.AccountImportDone, dbT0.Add(-48*time.Hour)),
			importJob(2, 1, model.AccountImportQueued, dbT0.Add(-time.Hour)),
			importJob(3, 1, model.AccountImportQueued, dbT0),
			importJob(4, 2, model.AccountImportQueued, dbT0),
		} {
			if err := db.Create(&j).Error; err != nil {
				t.Fatal(err)
			}
		}
		for user, want := range map[int64]bool{1: true, 2: true, 3: false} {
			if active, err := r.HasAccountImportJob(ctx, FileOf{UserID: user, Kind: "account"}); err != nil || active != want {
				t.Errorf("account %d has one: %v, %v", user, active, err)
			}
		}
		if at, err := r.AccountImportJobTimes(ctx, FileOf{UserID: 1, Kind: "account"}, dbT0.Add(-time.Hour)); err != nil || len(at) != 2 || !at[0].Equal(dbT0.Add(-time.Hour)) {
			t.Errorf("times %v, %v", at, err)
		}
		if err := db.Delete(&model.AccountImportJob{}, 3).Error; err != nil {
			t.Fatal(err)
		}
		if last, err := r.LastAccountImportJob(ctx, FileOf{UserID: 1, Kind: "account"}); err != nil || last.ID != 2 || last.FileSecret != nil {
			t.Errorf("last %+v, %v: want 2, without what reads its file", last, err)
		}

		j, ok, err := r.ClaimAccountImportJob(ctx, dbT0, stale)
		if err != nil || !ok || j.ID != 2 || j.Attempts != 1 || j.Status != model.AccountImportRunning || j.FileKey != "key-2" || string(j.FileSecret) != "secret" || j.ByUserID != 9 || !j.ClaimedAt.Equal(dbT0) {
			t.Fatalf("claimed %+v, %v, %v", j, ok, err)
		}
		if ok, err := r.RequeueAccountImportJob(ctx, 2, 1, 1, dbT0, dbT0); !ok || err != nil {
			t.Errorf("requeue: %v, %v", ok, err)
		}
		if j, _, _ = r.ClaimAccountImportJob(ctx, dbT0, stale); j.ID != 2 || j.Attempts != 2 {
			t.Errorf("claimed again %+v", j)
		}
		// Queued again with its attempt given back, it is claimed as that one.
		if ok, err := r.RequeueAccountImportJob(ctx, 2, 2, 1, dbT0, dbT0); !ok || err != nil {
			t.Errorf("requeue: %v, %v", ok, err)
		}
		if j, _, _ = r.ClaimAccountImportJob(ctx, dbT0, stale); j.ID != 2 || j.Attempts != 2 {
			t.Errorf("claimed a third time %+v", j)
		}
		// A heartbeat keeps it; without one another instance takes it, and
		// the first can no longer end it.
		later := dbT0.Add(10 * time.Minute)
		if err := r.HeartbeatAccountImportJob(ctx, 2, 2, later); err != nil {
			t.Fatal(err)
		}
		if j, _, _ = r.ClaimAccountImportJob(ctx, later, later.Add(-5*time.Minute)); j.ID != 4 {
			t.Errorf("claimed %+v, want 4: 2 is being worked on", j)
		}
		if j, ok, _ = r.ClaimAccountImportJob(ctx, later, later.Add(time.Second)); !ok || j.ID != 2 || j.Attempts != 3 {
			t.Errorf("claimed %+v, want 2 from the instance that died", j)
		}
		if ok, err := r.FinishAccountImportJob(ctx, 2, 2, "key-2", model.AccountImportDone, "{}", later); ok || err != nil {
			t.Errorf("the dead instance ended it: %v, %v", ok, err)
		}
		if ok, err := r.FinishAccountImportJob(ctx, 2, 3, "key-2", model.AccountImportDone, `{"tasks":1}`, later); !ok || err != nil {
			t.Errorf("finish: %v, %v", ok, err)
		}
		var row model.AccountImportJob
		if err := db.Take(&row, 2).Error; err != nil || row.Status != model.AccountImportDone || row.FileKey != "" || len(row.FileSecret) != 0 || row.Result != `{"tasks":1}` || !row.FinishedAt.Equal(later) {
			t.Errorf("finished %+v, %v: want its result and no file", row, err)
		}
		if left, err := r.ListDeletedFiles(ctx, model.FileStoreImports, "", 9); err != nil || len(left) != 1 || left[0].StorageKey != "key-2" {
			t.Errorf("to delete %+v, %v: want the file of the one that ended", left, err)
		}
	})
}

// Of jobs an account's uploads store at once, on any instance, one is stored,
// and the next once that one is over.
func TestCreateAccountImportJob_OneAnAccount(t *testing.T) {
	forEachImportJobDB(t, func(t *testing.T, db *gorm.DB, _ Repository) {
		ctx, r := context.Background(), keptByAddOn(t, db)
		if err := (addontest.Accounts{}).Create(db, addon.Account{ID: 7, Email: "ada@example.com"}); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		var stored atomic.Int32
		for id := range int64(6) {
			wg.Go(func() {
				created, err := r.CreateAccountImportJob(ctx, expected(t, r, importJob(id+1, 7, model.AccountImportQueued, dbT0)))
				if err != nil {
					t.Error(err)
				}
				if created {
					stored.Add(1)
				}
			})
		}
		wg.Wait()
		if n := countRows(db, &model.AccountImportJob{}, "user_id = ?", 7); n != 1 || stored.Load() != 1 {
			t.Errorf("%d are stored, %d said so", n, stored.Load())
		}
		if err := db.Model(&model.AccountImportJob{}).Where("user_id = ?", 7).Update("status", model.AccountImportDone).Error; err != nil {
			t.Fatal(err)
		}
		if created, err := r.CreateAccountImportJob(ctx, expected(t, r, importJob(9, 7, model.AccountImportQueued, dbT0))); !created || err != nil {
			t.Errorf("the next: %v, %v", created, err)
		}
		if created, err := r.CreateAccountImportJob(ctx, importJob(10, 8, model.AccountImportQueued, dbT0)); created || !errors.Is(err, ErrNoAccount) {
			t.Errorf("into no account: %v, %v", created, err)
		}

		// Whichever of its statements fails, it says so and stores nothing.
		boom, fails, n := errors.New("boom"), 0, 0
		step := func(tx *gorm.DB) {
			if n++; n == fails {
				_ = tx.AddError(boom)
			}
		}
		if err := (addontest.Accounts{}).Create(db, addon.Account{ID: 11, Email: "eve@example.com"}); err != nil {
			t.Fatal(err)
		}
		last := expected(t, r, importJob(11, 11, model.AccountImportQueued, dbT0))
		cb := db.Callback()
		if err := errors.Join(cb.Query().Before("gorm:query").Register("sweep", step), cb.Create().Before("gorm:create").Register("sweep", step),
			cb.Update().Before("gorm:update").Register("sweep", step), cb.Raw().Before("gorm:raw").Register("sweep", step), cb.Row().Before("gorm:row").Register("sweep", step)); err != nil {
			t.Fatal(err)
		}
		for i := 1; ; i++ {
			fails, n = i, 0
			created, err := r.CreateAccountImportJob(ctx, last)
			if n < i {
				if !created || err != nil {
					t.Errorf("with none failing: %v, %v", created, err)
				}
				break
			}
			if created || !errors.Is(err, boom) {
				t.Errorf("statement %d failed: %v, %v", i, created, err)
			}
		}
	})
}

// A file is deleted unless a job names it in time, and no job names one that is.
func TestExpectImportFile(t *testing.T) {
	forEachImportJobDB(t, func(t *testing.T, db *gorm.DB, _ Repository) {
		ctx, r, now := context.Background(), keptByAddOn(t, db), time.Now().UTC()
		if err := (addontest.Accounts{}).Create(db, addon.Account{ID: 7, Email: "ada@example.com"}); err != nil {
			t.Fatal(err)
		}
		toDelete := func(want ...string) {
			t.Helper()
			var got []string
			left, err := r.ListDeletedFiles(ctx, model.FileStoreImports, "", 9)
			for _, f := range left {
				got = append(got, f.StorageKey)
			}
			if err != nil || !slices.Equal(got, want) {
				t.Errorf("to delete %v, %v, want %v", got, err, want)
			}
		}
		if err := errors.Join(r.ExpectImportFile(ctx, "key-1", now.Add(time.Hour)), r.ExpectImportFile(ctx, "key-2", now.Add(-time.Second))); err != nil {
			t.Fatal(err)
		}
		toDelete("key-2")
		for id, want := range map[int64]error{2: errImportFileGone, 3: errImportFileGone} {
			if created, err := r.CreateAccountImportJob(ctx, importJob(id, 7, model.AccountImportQueued, now)); created || !errors.Is(err, want) {
				t.Errorf("job %d: %v, %v", id, created, err)
			}
		}
		if n := countRows(db, &model.AccountImportJob{}, "1 = 1"); n != 0 {
			t.Errorf("%d jobs without their file", n)
		}
		if created, err := r.CreateAccountImportJob(ctx, importJob(1, 7, model.AccountImportQueued, now)); !created || err != nil {
			t.Errorf("job 1: %v, %v", created, err)
		}
		if n := countRows(db, &model.DeletedFile{}, "storage_key = ?", "key-1"); n != 0 {
			t.Error("the file of a job that waits is to be deleted")
		}

		// One queued again waits until it is due.
		if _, ok, err := r.ClaimAccountImportJob(ctx, now, now); !ok || err != nil {
			t.Fatalf("claim: %v, %v", ok, err)
		}
		if ok, err := r.RequeueAccountImportJob(ctx, 1, 1, 1, now, now.Add(time.Minute)); !ok || err != nil {
			t.Fatalf("requeue: %v, %v", ok, err)
		}
		if _, ok, err := r.ClaimAccountImportJob(ctx, now.Add(59*time.Second), now); ok || err != nil {
			t.Errorf("claimed before it is due: %v, %v", ok, err)
		}
		if j, ok, err := r.ClaimAccountImportJob(ctx, now.Add(time.Minute), now); !ok || err != nil || j.Attempts != 2 {
			t.Errorf("not claimed once due: %+v, %v, %v", j, ok, err)
		}
	})
}

// Instances that claim at once each get a job of their own.
func TestClaimAccountImportJob_OneInstanceAJob(t *testing.T) {
	forEachImportJobDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		for id := range int64(4) {
			j := importJob(id+1, id+1, model.AccountImportQueued, dbT0)
			if err := db.Create(&j).Error; err != nil {
				t.Fatal(err)
			}
		}
		var wg sync.WaitGroup
		var claims [5]atomic.Int32
		for range 8 {
			wg.Go(func() {
				for {
					j, ok, err := r.ClaimAccountImportJob(ctx, dbT0, dbT0.Add(-time.Minute))
					if err != nil {
						t.Error(err)
					}
					if !ok {
						return
					}
					claims[j.ID].Add(1)
				}
			})
		}
		wg.Wait()
		for id := 1; id < len(claims); id++ {
			if n := claims[id].Load(); n > 1 {
				t.Errorf("job %d was claimed %d times", id, n)
			}
		}
	})
}

// A claim that loses every job it tries, and one the database fails.
func TestClaimAccountImportJob_LosesOrFails(t *testing.T) {
	forEachImportJobDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx, boom := context.Background(), errors.New("boom")
		j := importJob(1, 1, model.AccountImportQueued, dbT0)
		if err := db.Create(&j).Error; err != nil {
			t.Fatal(err)
		}
		lose := db.Callback().Update().Before("gorm:update")
		if err := lose.Register("lose", func(tx *gorm.DB) { tx.Where("1 = 0") }); err != nil {
			t.Fatal(err)
		}
		if _, ok, err := r.ClaimAccountImportJob(ctx, dbT0, dbT0); ok || err != nil {
			t.Errorf("a claim that lost: %v, %v", ok, err)
		}
		_ = db.Callback().Update().Remove("lose")
		if err := db.Callback().Update().Before("gorm:update").Register("fail", func(tx *gorm.DB) { _ = tx.AddError(boom) }); err != nil {
			t.Fatal(err)
		}
		if _, ok, err := r.ClaimAccountImportJob(ctx, dbT0, dbT0); ok || !errors.Is(err, boom) {
			t.Errorf("a failed claim: %v, %v", ok, err)
		}
		_ = db.Callback().Update().Remove("fail")
		if err := db.Callback().Query().Before("gorm:query").Register("fail", func(tx *gorm.DB) { _ = tx.AddError(boom) }); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Callback().Query().Remove("fail") }()
		if _, ok, err := r.ClaimAccountImportJob(ctx, dbT0, dbT0); ok || !errors.Is(err, boom) {
			t.Errorf("a failed read: %v, %v", ok, err)
		}
		if _, err := r.LastAccountImportJob(ctx, FileOf{UserID: 1, Kind: "account"}); !errors.Is(err, boom) || strings.Contains(err.Error(), "not found") {
			t.Errorf("a failed read of the last: %v", err)
		}
	})
}

// A job whose commit failed may be there, so its caller must keep its file.
func TestCreateAccountImportJob_TellsAFailedCommitApart(t *testing.T) {
	forEachImportJobDB(t, func(t *testing.T, plain *gorm.DB, _ Repository) {
		ctx, r := context.Background(), keptByAddOn(t, plain)
		if err := (addontest.Accounts{}).Create(plain, addon.Account{ID: 7, Email: "ada@example.com"}); err != nil {
			t.Fatal(err)
		}
		job := expected(t, r, importJob(1, 7, model.AccountImportQueued, dbT0))
		db := plain.Session(&gorm.Session{NewDB: true, Context: ctx})
		db.Statement.ConnPool = lostCommit{db.Statement.ConnPool}
		lost := NewWithAccounts(connOf{db}, func() addon.Accounts { return keptAccounts })
		if created, err := lost.CreateAccountImportJob(ctx, job); created || err == nil || errors.Is(err, ErrCommit) != (plain.Name() == "postgres") {
			t.Errorf("a lost reply: %v, %v", created, err)
		}
		if n := countRows(plain, &model.AccountImportJob{}, "id = ?", 1); n != 1 {
			t.Errorf("%d jobs are stored", n)
		}
		// Nothing was written by this one.
		if _, err := lost.CreateAccountImportJob(ctx, importJob(2, 8, model.AccountImportQueued, dbT0)); err == nil || errors.Is(err, ErrCommit) {
			t.Errorf("into no account: %v", err)
		}
	})
}

// An end whose commit failed may count, so its caller says so.
func TestFinishAccountImportJob_TellsAFailedCommitApart(t *testing.T) {
	forEachImportJobDB(t, func(t *testing.T, plain *gorm.DB, _ Repository) {
		ctx := context.Background()
		job := importJob(1, 7, model.AccountImportRunning, dbT0)
		job.Attempts = 1
		if err := plain.Create(&job).Error; err != nil {
			t.Fatal(err)
		}
		db := plain.Session(&gorm.Session{NewDB: true, Context: ctx})
		db.Statement.ConnPool = lostCommit{db.Statement.ConnPool}
		lost := NewWithAccounts(connOf{db}, func() addon.Accounts { return keptAccounts })
		if ended, err := lost.FinishAccountImportJob(ctx, 1, 1, "key", model.AccountImportDone, "", dbT0); ended || err == nil || errors.Is(err, ErrCommit) != (plain.Name() == "postgres") {
			t.Errorf("a lost reply: %v, %v", ended, err)
		}
		if err := plain.Migrator().DropTable(&model.DeletedFile{}); err != nil {
			t.Fatal(err)
		}
		if err := plain.Model(&job).Update("status", model.AccountImportRunning).Error; err != nil {
			t.Fatal(err)
		}
		if ended, err := lost.FinishAccountImportJob(ctx, 1, 1, "key", model.AccountImportDone, "", dbT0); ended || err == nil || errors.Is(err, ErrCommit) {
			t.Errorf("a file that cannot be listed: %v, %v", ended, err)
		}
	})
}
