// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"database/sql"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// sessions is a table of sessions of account 7 on machine 5, to restart.
type sessions struct {
	t  *testing.T
	db *gorm.DB
	r  Repository
}

func (s sessions) add(row model.Session) {
	s.t.Helper()
	if row.UserID == 0 {
		row.UserID, row.MachineID, row.WorkspaceID = 7, 5, 1
	}
	if row.Status == "" {
		row.Status = "running"
	}
	if row.CreatedAt.IsZero() {
		row.CreatedAt = time.Now().Add(-time.Hour)
	}
	if err := s.db.Create(&row).Error; err != nil {
		s.t.Fatal(err)
	}
}

// get is the row, or the zero one once it is gone.
func (s sessions) get(id int64) (row model.Session) {
	s.db.Limit(1).Find(&row, id)
	return row
}

func (s sessions) mark(id int64, holder string, until time.Duration) bool {
	s.t.Helper()
	now := time.Now().UTC()
	ok, err := s.r.MarkSessionRestarting(s.t.Context(), id, 7, holder, false, now, now.Add(until))
	if err != nil {
		s.t.Fatal(err)
	}
	return ok
}

// report is the daemon saying id was killed, again as one to start again.
func (s sessions) report(id int64, again bool) {
	s.t.Helper()
	now, code := time.Now(), 3
	var err error
	if again {
		err = s.r.KeepSessionForRestart(s.t.Context(), id, 5, &code, now, false)
	} else {
		err = s.r.UpdateSessionState(s.t.Context(), id, 5, "killed", &code, &now, false)
	}
	if err != nil {
		s.t.Fatal(err)
	}
	if err := s.r.DeleteFinishedSession(s.t.Context(), id); err != nil {
		s.t.Fatal(err)
	}
}

func onSessions(t *testing.T, fn func(t *testing.T, s sessions)) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		if err := db.AutoMigrate(&model.Session{}, &model.Machine{}, &model.AccountMove{}); err != nil {
			t.Fatal(err)
		}
		fn(t, sessions{t, db, r})
	})
}

// A session is marked only while it is its owner's, starting or running, not
// ended, under no mark that has yet to run out, and asked to stop or not as the
// caller read it: the mark takes an earlier wish off.
func TestMarkSessionRestarting(t *testing.T) {
	onSessions(t, func(t *testing.T, s sessions) {
		ended := time.Now()
		for _, row := range []model.Session{
			{ID: 1}, {ID: 2, Status: "starting"}, {ID: 3, StopAsked: true}, {ID: 4, Status: "away"},
			{ID: 5, EndedAt: &ended}, {ID: 6, RestartAt: &ended},
		} {
			s.add(row)
		}
		for _, id := range []int64{3, 4, 5, 6, 9} {
			if s.mark(id, "a", time.Minute) {
				t.Errorf("marked %d", id)
			}
		}
		now := time.Now().UTC()
		if ok, err := s.r.MarkSessionRestarting(t.Context(), 1, 8, "a", false, now, now.Add(time.Minute)); ok || err != nil {
			t.Errorf("another account's: %v %v", ok, err)
		}
		// One asked to stop before it was read is marked, the wish taken off.
		s.add(model.Session{ID: 7, StopAsked: true})
		now = time.Now().UTC()
		if ok, err := s.r.MarkSessionRestarting(t.Context(), 7, 7, "a", true, now, now.Add(time.Minute)); !ok || err != nil || s.get(7).StopAsked {
			t.Errorf("asked before: %v %v %+v", ok, err, s.get(7))
		}
		if !s.mark(1, "a", time.Minute) || !s.mark(2, "a", -time.Second) {
			t.Fatal("not marked")
		}
		if s.mark(1, "b", time.Minute) {
			t.Error("marked twice")
		}
		// One that ran out is no mark.
		if !s.mark(2, "b", time.Minute) || s.get(2).RestartClaim != "b" {
			t.Errorf("row %+v", s.get(2))
		}
		if got := s.get(1); got.Status != "running" || got.RestartClaim != "a" || got.RestartAt != nil {
			t.Errorf("row %+v", got)
		}
	})
}

// The end of a marked session keeps the row and its status, so it goes on
// filling its place. One asked to stop, and one whose mark has run out, end as
// any other.
func TestTheEndOfASessionBeingRestarted(t *testing.T) {
	onSessions(t, func(t *testing.T, s sessions) {
		for _, again := range []bool{false, true} {
			base := int64(1)
			if again {
				base = 11
			}
			held, stopped, expired := base, base+1, base+2
			quiet := time.Now().Add(-time.Hour)
			for _, id := range []int64{held, stopped, expired} {
				s.add(model.Session{ID: id, QuietSince: &quiet})
			}
			s.mark(held, "a", time.Minute)
			s.mark(stopped, "a", time.Minute)
			s.mark(expired, "a", -time.Second)
			if err := s.r.RecordStopAsked(t.Context(), stopped, 7); err != nil {
				t.Fatal(err)
			}
			for _, id := range []int64{held, stopped, expired} {
				s.report(id, again)
				s.report(id, again) // a killed one is reported twice
			}
			if got := s.get(held); got.Status != "running" || got.EndedAt == nil || got.RestartAt != nil || got.ExitCode == nil || *got.ExitCode != 3 || got.QuietSince != nil {
				t.Errorf("again %v: held %+v", again, got)
			}
			for _, id := range []int64{stopped, expired} {
				got := s.get(id)
				switch {
				case !again:
					if got.ID != 0 {
						t.Errorf("session %d is %+v", id, got)
					}
				// Told to start it again, it goes away, and waits for that
				// unless asked to stop.
				case got.Status != "away" || (got.RestartAt == nil) != (id == stopped):
					t.Errorf("again: session %d is %+v", id, got)
				}
			}
		}
	})
}

// Only the restart that marked an ended session takes its place, with no hook
// asked; one asked to stop, or not ended, is not taken.
func TestReplaceSession(t *testing.T) {
	asked := 0
	SetHooks([]addon.Hooks{{AgentStarting: func(*gorm.DB, addon.AgentSession) error {
		asked++
		return errors.New("no place")
	}}})
	t.Cleanup(func() { SetHooks(nil) })

	onSessions(t, func(t *testing.T, s sessions) {
		for id := int64(1); id <= 4; id++ {
			s.add(model.Session{ID: id})
			s.mark(id, "a", time.Minute)
		}
		for _, id := range []int64{1, 3, 4} {
			s.report(id, false)
		}
		if err := s.r.RecordStopAsked(t.Context(), 3, 7); err != nil {
			t.Fatal(err)
		}
		next := model.Session{ID: 10, UserID: 7, MachineID: 5, WorkspaceID: 1, Status: "starting"}
		for name, c := range map[string]struct {
			old, user int64
			holder    string
		}{
			"not ended": {2, 7, "a"}, "asked to stop": {3, 7, "a"}, "another's mark": {1, 7, "b"},
			"another account's": {1, 8, "a"}, "not there": {9, 7, "a"},
		} {
			row := next
			row.UserID = c.user
			if _, ok, err := s.r.ReplaceSession(t.Context(), c.old, c.holder, row); ok || err != nil {
				t.Errorf("%s: replaced %v, %v", name, ok, err)
			}
		}
		if s.get(10).ID != 0 || s.get(1).ID == 0 || s.get(3).ID == 0 {
			t.Errorf("a refused replace wrote")
		}

		got, ok, err := s.r.ReplaceSession(t.Context(), 1, "a", next)
		if err != nil || !ok || got.ID != 10 || s.get(1).ID != 0 || s.get(10).Status != "starting" {
			t.Errorf("replaced %+v %v %v", got, ok, err)
		}

		// The write of the new one fails: the old one keeps its place.
		if _, ok, err := s.r.ReplaceSession(t.Context(), 4, "a", next); ok || err == nil || s.get(4).ID == 0 {
			t.Errorf("replaced %v, %v", ok, err)
		}

		// Postgres at REPEATABLE READ tells the second of two so: no error.
		if err := s.db.Callback().Create().Before("gorm:create").Register("meanwhile", func(tx *gorm.DB) {
			_ = tx.AddError(&pgconn.PgError{Code: "40001"})
		}); err != nil {
			t.Fatal(err)
		}
		next.ID = 30
		if _, ok, err := s.r.ReplaceSession(t.Context(), 4, "a", next); ok || err != nil || s.get(4).ID == 0 {
			t.Errorf("written meanwhile: replaced %v, %v", ok, err)
		}
		if err := s.db.Callback().Create().Remove("meanwhile"); err != nil {
			t.Fatal(err)
		}
	})
	if asked != 0 {
		t.Errorf("the hook was asked %d times", asked)
	}
}

// The one marked is not taken once its mark has run out, though nobody else
// has marked it, nor once it waits to be started again, nor once its workspace
// has another ID.
func TestReplaceSessionNoLongerItsToTake(t *testing.T) {
	onSessions(t, func(t *testing.T, s sessions) {
		for id := int64(1); id <= 3; id++ {
			s.add(model.Session{ID: id})
			s.mark(id, "a", time.Minute)
			s.report(id, false)
		}
		expire := func(id int64) {
			t.Helper()
			if err := s.db.Model(&model.Session{}).Where("id = ?", id).Update("restart_until", time.Now().UTC().Add(-time.Second)).Error; err != nil {
				t.Fatal(err)
			}
		}
		expire(1)
		expire(2)
		s.report(2, true) // a replaced secret: it waits, and fills no place
		if err := s.db.Model(&model.Session{}).Where("id = ?", 3).Update("workspace_id", 2).Error; err != nil {
			t.Fatal(err)
		}
		for name, old := range map[string]int64{"run out": 1, "waiting": 2, "workspace moved": 3} {
			row := model.Session{ID: 10 + old, UserID: 7, MachineID: 5, WorkspaceID: 1, Status: "starting"}
			if _, ok, err := s.r.ReplaceSession(t.Context(), old, "a", row); ok || err != nil || s.get(old).ID == 0 || s.get(row.ID).ID != 0 {
				t.Errorf("%s: replaced %v, %v", name, ok, err)
			}
		}
	})
}

// A write of the old one's row beside the replacement, its end being reported
// twice, is no other restart: the replacement is tried again.
func TestReplaceSessionWrittenMeanwhile(t *testing.T) {
	onSessions(t, func(t *testing.T, s sessions) {
		s.add(model.Session{ID: 1})
		s.mark(1, "a", time.Minute)
		s.report(1, false)
		next := model.Session{ID: 10, UserID: 7, MachineID: 5, WorkspaceID: 1, Status: "starting"}

		var told atomic.Bool
		if err := s.db.Callback().Delete().Before("gorm:delete").Register("meanwhile", func(tx *gorm.DB) {
			if told.CompareAndSwap(false, true) {
				_ = tx.AddError(&pgconn.PgError{Code: "40001"})
			}
		}); err != nil {
			t.Fatal(err)
		}
		if _, ok, err := s.r.ReplaceSession(t.Context(), 1, "a", next); !ok || err != nil {
			t.Fatalf("replaced %v, %v", ok, err)
		}
		if err := s.db.Callback().Delete().Remove("meanwhile"); err != nil {
			t.Fatal(err)
		}
		if s.db.Dialector.Name() != "postgres" {
			return
		}

		// The same from Postgres itself, at the level that says so.
		var name string
		s.db.Raw("SELECT current_database()").Scan(&name)
		if err := s.db.Exec("ALTER DATABASE " + name + " SET default_transaction_isolation = 'repeatable read'").Error; err != nil {
			t.Fatal(err)
		}
		pool, err := s.db.DB()
		if err != nil {
			t.Fatal(err)
		}
		pool.SetMaxIdleConns(0) // so each new one has it
		pool.SetMaxIdleConns(4)
		s.add(model.Session{ID: 2})
		s.mark(2, "a", time.Minute)
		s.report(2, false)
		other := s.db.Begin()
		if err := other.Model(&model.Session{}).Where("id = ?", 2).Update("exit_code", 4).Error; err != nil {
			t.Fatal(err)
		}
		done := make(chan bool)
		go func() {
			row := next
			row.ID = 20
			_, ok, err := s.r.ReplaceSession(t.Context(), 2, "a", row)
			if err != nil {
				t.Error(err)
			}
			done <- ok
		}()
		time.Sleep(300 * time.Millisecond) // until it waits on the row
		if err := other.Commit().Error; err != nil {
			t.Fatal(err)
		}
		if !<-done || s.get(2).ID != 0 || s.get(20).ID == 0 {
			t.Error("lost to a second report of the end")
		}
	})
}

// A restart given up takes its own mark off, and an ended session with it.
func TestAbandonSessionRestart(t *testing.T) {
	onSessions(t, func(t *testing.T, s sessions) {
		for id := int64(1); id <= 3; id++ {
			s.add(model.Session{ID: id})
			s.mark(id, "a", time.Minute)
		}
		s.report(2, false)
		s.report(3, false)
		for _, c := range []struct {
			id     int64
			holder string
		}{{1, "a"}, {2, "a"}, {3, "b"}} {
			if err := s.r.AbandonSessionRestart(t.Context(), c.id, c.holder); err != nil {
				t.Fatal(err)
			}
		}
		if got := s.get(1); got.Status != "running" || got.RestartClaim != "" || got.RestartUntil != nil {
			t.Errorf("abandoned %+v", got)
		}
		if s.get(2).ID != 0 || s.get(3).RestartClaim != "a" {
			t.Errorf("ended %+v, another's %+v", s.get(2), s.get(3))
		}
		// Its end is any session's end from here on.
		s.report(1, false)
		if s.get(1).ID != 0 {
			t.Errorf("row %+v", s.get(1))
		}
	})
}

// A heartbeat that does not name a session being restarted says it has ended:
// its row is kept for the restart, until the mark runs out.
func TestReconcileASessionBeingRestarted(t *testing.T) {
	onSessions(t, func(t *testing.T, s sessions) {
		quiet := time.Now().Add(-time.Hour)
		for id := int64(1); id <= 4; id++ {
			s.add(model.Session{ID: id, QuietSince: &quiet})
		}
		s.add(model.Session{ID: 5, Status: "starting", CreatedAt: time.Now()})
		s.mark(1, "a", time.Minute)  // named by the machine
		s.mark(2, "a", time.Minute)  // not named
		s.mark(3, "a", -time.Second) // not named, its mark run out
		s.mark(4, "a", time.Minute)  // not named, asked to stop
		s.mark(5, "a", time.Minute)  // not named, too new to have been heard of
		if err := s.r.RecordStopAsked(t.Context(), 4, 7); err != nil {
			t.Fatal(err)
		}
		if err := s.r.ReconcileSessions(t.Context(), 5, []int64{1}, time.Now().Add(-time.Minute)); err != nil {
			t.Fatal(err)
		}
		if got := s.get(1); got.ID == 0 || got.EndedAt != nil {
			t.Errorf("named %+v", got)
		}
		// An ended one is not said to be silent.
		if got := s.get(2); got.Status != "running" || got.EndedAt == nil || got.QuietSince != nil {
			t.Errorf("not named %+v", got)
		}
		if s.get(3).ID != 0 || s.get(4).ID != 0 {
			t.Errorf("run out %+v, asked to stop %+v", s.get(3), s.get(4))
		}
		if got := s.get(5); got.ID == 0 || got.EndedAt != nil {
			t.Errorf("too new %+v", got)
		}
		// With nothing running at all.
		if err := s.r.ReconcileSessions(t.Context(), 5, nil, time.Now().Add(-time.Minute)); err != nil {
			t.Fatal(err)
		}
		if got := s.get(1); got.ID == 0 || got.EndedAt == nil {
			t.Errorf("gone %+v", got)
		}
	})
}

// A server that stopped in the middle of a restart leaves no dead agent: the
// sweep removes it once the mark has run out, its machine heard from or not.
func TestTheSweepEndsARestartNobodyFinished(t *testing.T) {
	onSessions(t, func(t *testing.T, s sessions) {
		ended, past, later := time.Now().UTC().Add(-time.Hour), time.Now().UTC().Add(-time.Second), time.Now().UTC().Add(time.Minute)
		s.add(model.Session{ID: 1, EndedAt: &ended, RestartClaim: "a", RestartUntil: &past})
		s.add(model.Session{ID: 2, EndedAt: &ended, RestartClaim: "a", RestartUntil: &later})
		s.add(model.Session{ID: 3, RestartClaim: "a", RestartUntil: &past})
		// One waiting to be started again, under a claim that ran out.
		s.add(model.Session{ID: 4, Status: "away", EndedAt: &ended, RestartAt: &ended, RestartClaim: "a", RestartUntil: &past})
		if n, err := s.r.DeleteFinishedSessions(t.Context()); n != 1 || err != nil {
			t.Errorf("deleted %d, %v", n, err)
		}
		if s.get(1).ID != 0 || s.get(2).ID == 0 || s.get(3).ID == 0 || s.get(4).ID == 0 {
			t.Errorf("left %+v %+v %+v %+v", s.get(1), s.get(2), s.get(3), s.get(4))
		}
	})
}

// Of several restarting one session at once, one marks it, and one takes its
// place, at each isolation level an operator may set.
func TestRestartASessionOnce(t *testing.T) {
	onSessions(t, func(t *testing.T, s sessions) {
		levels := []sql.IsolationLevel{sql.LevelDefault}
		if s.db.Dialector.Name() == "postgres" {
			levels = append(levels, sql.LevelRepeatableRead)
		}
		var id atomic.Int64
		for _, level := range levels {
			if level != sql.LevelDefault {
				var name string
				s.db.Raw("SELECT current_database()").Scan(&name)
				if err := s.db.Exec("ALTER DATABASE " + name + " SET default_transaction_isolation = 'repeatable read'").Error; err != nil {
					t.Fatal(err)
				}
				pool, err := s.db.DB()
				if err != nil {
					t.Fatal(err)
				}
				pool.SetMaxIdleConns(0) // so each new one has it
				pool.SetMaxIdleConns(4)
			}
			for range 5 {
				old := id.Add(1)
				s.add(model.Session{ID: old})
				var won atomic.Int32
				race := func(fn func() (bool, error)) {
					t.Helper()
					won.Store(0)
					var wg sync.WaitGroup
					for range 4 {
						wg.Go(func() {
							ok, err := fn()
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
						t.Errorf("%s: %d won session %d", level, won.Load(), old)
					}
				}
				race(func() (bool, error) {
					now := time.Now().UTC()
					return s.r.MarkSessionRestarting(t.Context(), old, 7, "a", false, now, now.Add(time.Minute))
				})
				s.report(old, false)
				race(func() (bool, error) {
					_, ok, err := s.r.ReplaceSession(t.Context(), old, "a", model.Session{ID: 1000 + id.Add(1), UserID: 7, WorkspaceID: 1, Status: "starting"})
					return ok, err
				})
			}
		}
	})
}
