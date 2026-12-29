// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func forEachImportJobDB(t *testing.T, fn func(t *testing.T, db *gorm.DB, r Repository)) {
	t.Helper()
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		if err := db.AutoMigrate(&model.AccountImportJob{}); err != nil {
			t.Fatal(err)
		}
		fn(t, db, r)
	})
}

func importJob(id, user int64, status int16, at time.Time) model.AccountImportJob {
	return model.AccountImportJob{ID: id, UserID: user, ByUserID: 9, Status: status, File: []byte("file"), CreatedAt: at, UpdatedAt: at}
}

func TestAccountImportJobs_ALifeOfOne(t *testing.T) {
	forEachImportJobDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx, stale := context.Background(), dbT0.Add(-5*time.Minute)
		if _, err := r.LastAccountImportJob(ctx, 1); !errors.Is(err, ErrNotFound) {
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
			if err := r.CreateAccountImportJob(ctx, j); err != nil {
				t.Fatal(err)
			}
		}
		if ids, err := r.ActiveAccountImportJobs(ctx, 1); err != nil || !slices.Equal(ids, []int64{2, 3}) {
			t.Errorf("active %v, %v", ids, err)
		}
		if at, err := r.AccountImportJobTimes(ctx, 1, dbT0.Add(-time.Hour)); err != nil || len(at) != 2 || !at[0].Equal(dbT0.Add(-time.Hour)) {
			t.Errorf("times %v, %v", at, err)
		}
		if err := r.DeleteAccountImportJob(ctx, 3); err != nil {
			t.Fatal(err)
		}
		if last, err := r.LastAccountImportJob(ctx, 1); err != nil || last.ID != 2 || last.File != nil {
			t.Errorf("last %+v, %v: want 2, without its file", last, err)
		}

		j, ok, err := r.ClaimAccountImportJob(ctx, dbT0, stale)
		if err != nil || !ok || j.ID != 2 || j.Attempts != 1 || j.Status != model.AccountImportRunning || string(j.File) != "file" || j.ByUserID != 9 || !j.ClaimedAt.Equal(dbT0) {
			t.Fatalf("claimed %+v, %v, %v", j, ok, err)
		}
		if ok, err := r.RequeueAccountImportJob(ctx, 2, 1, dbT0); !ok || err != nil {
			t.Errorf("requeue: %v, %v", ok, err)
		}
		if j, _, _ = r.ClaimAccountImportJob(ctx, dbT0, stale); j.ID != 2 || j.Attempts != 2 {
			t.Errorf("claimed again %+v", j)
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
		if ok, err := r.FinishAccountImportJob(ctx, 2, 2, model.AccountImportDone, "{}", later); ok || err != nil {
			t.Errorf("the dead instance ended it: %v, %v", ok, err)
		}
		if ok, err := r.FinishAccountImportJob(ctx, 2, 3, model.AccountImportDone, `{"tasks":1}`, later); !ok || err != nil {
			t.Errorf("finish: %v, %v", ok, err)
		}
		var row model.AccountImportJob
		if err := db.Take(&row, 2).Error; err != nil || row.Status != model.AccountImportDone || len(row.File) != 0 || row.Result != `{"tasks":1}` || !row.FinishedAt.Equal(later) {
			t.Errorf("finished %+v, %v: want its result and no file", row, err)
		}
	})
}

// Instances that claim at once each get a job of their own.
func TestClaimAccountImportJob_OneInstanceAJob(t *testing.T) {
	forEachImportJobDB(t, func(t *testing.T, _ *gorm.DB, r Repository) {
		ctx := context.Background()
		for id := range int64(4) {
			if err := r.CreateAccountImportJob(ctx, importJob(id+1, id+1, model.AccountImportQueued, dbT0)); err != nil {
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
		if err := r.CreateAccountImportJob(ctx, importJob(1, 1, model.AccountImportQueued, dbT0)); err != nil {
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
		if _, err := r.LastAccountImportJob(ctx, 1); !errors.Is(err, boom) || strings.Contains(err.Error(), "not found") {
			t.Errorf("a failed read of the last: %v", err)
		}
	})
}
