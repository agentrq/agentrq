// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"database/sql"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// A session is replaced only while it is its owner's, starting or running,
// and not asked to stop; the new one takes its place with no hook asked.
func TestReplaceSession(t *testing.T) {
	asked := 0
	SetHooks([]addon.Hooks{{AgentStarting: func(*gorm.DB, addon.AgentSession) error {
		asked++
		return errors.New("no place")
	}}})
	t.Cleanup(func() { SetHooks(nil) })

	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		if err := db.AutoMigrate(&model.Session{}); err != nil {
			t.Fatal(err)
		}
		add := func(id int64, status string, stopAsked bool) {
			t.Helper()
			if err := db.Create(&model.Session{ID: id, UserID: 7, MachineID: 5, WorkspaceID: 1, Status: status, StopAsked: stopAsked}).Error; err != nil {
				t.Fatal(err)
			}
		}
		add(1, "running", false)
		add(2, "starting", false)
		add(3, "running", true)
		add(4, "away", false)
		status := func(id int64) string {
			var s model.Session
			if err := db.First(&s, id).Error; err != nil {
				return ""
			}
			return s.Status
		}
		next := model.Session{ID: 10, UserID: 7, MachineID: 5, WorkspaceID: 1, Status: "starting"}

		for name, old := range map[string]struct{ id, user int64 }{
			"asked to stop": {3, 7}, "away": {4, 7}, "not there": {9, 7}, "another account's": {1, 8},
		} {
			s := next
			s.UserID = old.user
			if _, ok, err := r.ReplaceSession(t.Context(), old.id, s); ok || err != nil {
				t.Errorf("%s: replaced %v, %v", name, ok, err)
			}
		}
		if status(10) != "" || status(1) != "running" || status(3) != "running" {
			t.Errorf("a refused replace wrote: %q %q %q", status(10), status(1), status(3))
		}

		for i, old := range []int64{1, 2} {
			s := next
			s.ID += int64(i)
			got, ok, err := r.ReplaceSession(t.Context(), old, s)
			if err != nil || !ok || got.ID != s.ID || status(old) != "away" || status(s.ID) != "starting" {
				t.Errorf("replace %d: %+v %v %v; old %q, new %q", old, got, ok, err, status(old), status(s.ID))
			}
		}

		// The write of the new one fails: the old one keeps its place.
		add(5, "running", false)
		taken := next
		taken.ID = 10
		if _, ok, err := r.ReplaceSession(t.Context(), 5, taken); ok || err == nil || status(5) != "running" {
			t.Errorf("replaced %v, %v; old %q", ok, err, status(5))
		}

		// Postgres at REPEATABLE READ tells the second of two so: no error.
		if err := db.Callback().Create().Before("gorm:create").Register("meanwhile", func(tx *gorm.DB) {
			_ = tx.AddError(&pgconn.PgError{Code: "40001"})
		}); err != nil {
			t.Fatal(err)
		}
		taken.ID = 30
		if _, ok, err := r.ReplaceSession(t.Context(), 5, taken); ok || err != nil || status(5) != "running" {
			t.Errorf("written meanwhile: replaced %v, %v; old %q", ok, err, status(5))
		}
		if err := db.Callback().Create().Remove("meanwhile"); err != nil {
			t.Fatal(err)
		}
	})
	if asked != 0 {
		t.Errorf("the hook was asked %d times", asked)
	}
}

// Of several replacing one session at once, one does, at each isolation level
// an operator may set.
func TestReplaceSessionOnce(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		if err := db.AutoMigrate(&model.Session{}); err != nil {
			t.Fatal(err)
		}
		levels := []sql.IsolationLevel{sql.LevelDefault}
		if db.Dialector.Name() == "postgres" {
			levels = append(levels, sql.LevelRepeatableRead)
		}
		var id atomic.Int64
		for _, level := range levels {
			if level != sql.LevelDefault {
				var name string
				db.Raw("SELECT current_database()").Scan(&name)
				if err := db.Exec("ALTER DATABASE " + name + " SET default_transaction_isolation = 'repeatable read'").Error; err != nil {
					t.Fatal(err)
				}
				pool, err := db.DB()
				if err != nil {
					t.Fatal(err)
				}
				pool.SetMaxIdleConns(0) // so each new one has it
				pool.SetMaxIdleConns(4)
			}
			for range 5 {
				old := id.Add(1)
				if err := db.Create(&model.Session{ID: old, UserID: 7, Status: "running"}).Error; err != nil {
					t.Fatal(err)
				}
				var won atomic.Int32
				var wg sync.WaitGroup
				for range 4 {
					wg.Go(func() {
						_, ok, err := r.ReplaceSession(t.Context(), old, model.Session{ID: 1000 + id.Add(1), UserID: 7, Status: "starting"})
						if err != nil {
							t.Error(err)
						}
						if ok {
							won.Add(1)
						}
					})
				}
				wg.Wait()
				if won.Load() != 1 {
					t.Errorf("%s: %d replaced session %d", level, won.Load(), old)
				}
			}
		}
	})
}
