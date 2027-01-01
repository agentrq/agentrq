// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package maintenance

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"

	"github.com/agentrq/agentrq/backend/internal/data/dataerr"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/data/writepass"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
)

type gormConn struct{ db *gorm.DB }

func (c gormConn) Conn(context.Context) *gorm.DB { return c.db }
func (c gormConn) Close(context.Context)         {}

// note is a row of anybody's.
type note struct {
	ID   int64 `gorm:"primaryKey"`
	Text string
}

func (note) TableName() string { return "Odd notes" }

func open(t *testing.T, d gorm.Dialector) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(d, &gorm.Config{Logger: logger.Discard, TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if pool, err := db.DB(); err == nil {
			_ = pool.Close()
		}
	})
	return db
}

func prepared(t *testing.T, db *gorm.DB) *gorm.DB {
	t.Helper()
	if err := db.AutoMigrate(&note{}, &model.ServerMaintenance{}, &model.ServerMaintenanceInstance{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TABLE cluster_instances (id integer)").Error; err != nil {
		t.Fatal(err)
	}
	if err := dbconn.Guard(db); err != nil {
		t.Fatal(err)
	}
	return db
}

func sqliteDB(t *testing.T) *gorm.DB {
	return prepared(t, open(t, sqlite.Open("file:"+filepath.Join(t.TempDir(), "m.db")+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_txlock=immediate")))
}

func postgresDB(t *testing.T) *gorm.DB {
	t.Helper()
	server := os.Getenv("AGENTRQ_TEST_POSTGRES_DSN")
	if server == "" {
		t.Skip("AGENTRQ_TEST_POSTGRES_DSN is not set")
	}
	admin := open(t, postgres.Open(server))
	name := fmt.Sprintf("maintenance_%d", time.Now().UnixNano())
	if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)") })
	return prepared(t, open(t, postgres.Open(server+" dbname="+name)))
}

func onBoth(t *testing.T, test func(t *testing.T, db *gorm.DB, r Repository)) {
	t.Run("sqlite", func(t *testing.T) { db := sqliteDB(t); test(t, db, New(gormConn{db})) })
	t.Run("postgres", func(t *testing.T) { db := postgresDB(t); test(t, db, New(gormConn{db})) })
}

var ctx = context.Background()

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// begun is maintenance switched on, with every guard in place.
func begun(t *testing.T, r Repository) model.ServerMaintenance {
	t.Helper()
	m, err := r.Begin(ctx, model.ServerMaintenance{Message: "moving"})
	must(t, err)
	must(t, r.Shut(ctx, m.Round))
	return m
}

func notes(t *testing.T, db *gorm.DB) string {
	t.Helper()
	rows := []note{}
	must(t, db.Order("id").Find(&rows).Error)
	return fmt.Sprint(rows)
}

func TestEveryWriteIsRefusedAndTheAdminsAreNot(t *testing.T) {
	onBoth(t, func(t *testing.T, db *gorm.DB, r Repository) {
		must(t, db.Create(&[]note{{1, "a"}, {2, "b"}}).Error)
		if m, err := r.State(ctx); err != nil || m.Phase != PhaseOff {
			t.Fatalf("State = %+v, %v", m, err)
		}
		m := begun(t, r)
		if got, err := r.State(ctx); err != nil || got.Phase != PhaseOn || got.Round != m.Round || got.OnAt == nil || got.Message != "moving" {
			t.Fatalf("State = %+v, %v", got, err)
		}
		if names, err := r.Unguarded(ctx); err != nil || len(names) != 0 {
			t.Fatalf("Unguarded = %v, %v", names, err)
		}
		before := notes(t, db)
		insert := `INSERT INTO "Odd notes" (id, text) VALUES (9, 'x')`
		for name, write := range map[string]func(*gorm.DB) error{
			"create": func(db *gorm.DB) error { return db.Create(&note{ID: 9}).Error },
			"do nothing": func(db *gorm.DB) error {
				return db.Clauses(clause.OnConflict{DoNothing: true}).Create(&note{ID: 1}).Error
			},
			"update": func(db *gorm.DB) error { return db.Model(&note{ID: 1}).Update("text", "x").Error },
			"delete": func(db *gorm.DB) error { return db.Delete(&note{ID: 1}).Error },
			"exec":   func(db *gorm.DB) error { return db.Exec(insert).Error },
			"returning": func(db *gorm.DB) error {
				var id int64
				return db.Raw(insert + " RETURNING id").Scan(&id).Error
			},
			"in a transaction": func(db *gorm.DB) error {
				return db.Transaction(func(tx *gorm.DB) error {
					var id int64
					return tx.Raw(insert + " RETURNING id").Scan(&id).Error
				})
			},
			"state": func(db *gorm.DB) error {
				return db.Model(&model.ServerMaintenance{ID: 1}).Update("phase", PhaseOff).Error
			},
		} {
			request, _ := writepass.WithRequest(ctx)
			for _, c := range []context.Context{ctx, request, writepass.WithServer(ctx)} {
				if err := write(db.WithContext(c)); !errors.Is(err, dataerr.ErrMaintenance) {
					t.Errorf("%s = %v", name, err)
				}
			}
		}
		// Past gorm and its pool too.
		pool, err := db.DB()
		must(t, err)
		if _, err := pool.Exec(insert); err == nil {
			t.Error("a write on the pool itself went through")
		}
		if got := notes(t, db); got != before {
			t.Fatalf("notes = %s, were %s", got, before)
		}
		must(t, db.WithContext(writepass.WithServer(ctx)).Exec("INSERT INTO cluster_instances (id) VALUES (1)").Error)

		// One connection, so what an admin's write leaves on it would show.
		pool.SetMaxOpenConns(1)
		admin := db.WithContext(writepass.WithAdmin(ctx))
		must(t, admin.Create(&note{3, "c"}).Error)
		must(t, admin.Exec(`UPDATE "Odd notes" SET text = 'd' WHERE id = 3`).Error)
		must(t, admin.Transaction(func(tx *gorm.DB) error { return tx.Delete(&note{ID: 1}).Error }))
		if err := admin.Exec("INSERT INTO nothing_here (id) VALUES (1)").Error; err == nil {
			t.Error("a broken statement of an admin's passed")
		}
		if got := notes(t, db); got != "[{2 b} {3 d}]" {
			t.Fatalf("notes = %s", got)
		}
		if err := db.Create(&note{ID: 9}).Error; !errors.Is(err, dataerr.ErrMaintenance) {
			t.Fatalf("a write after an admin's = %v", err)
		}
		// Reading goes on.
		must(t, db.Transaction(func(tx *gorm.DB) error { return tx.Find(&[]note{}).Error }, &sql.TxOptions{ReadOnly: true}))

		was, err := r.End(ctx)
		if err != nil || was.Phase != PhaseOn {
			t.Fatalf("End = %+v, %v", was, err)
		}
		must(t, db.Create(&note{ID: 9}).Error)
		must(t, admin.Create(&note{ID: 10}).Error)
		if clean, err := r.Clean(ctx); err != nil || !clean {
			t.Fatalf("Clean = %v, %v", clean, err)
		}
		tables, err := r.(*repository).tables(db)
		must(t, err)
		if slices.ContainsFunc(tables, func(t table) bool { return t.Placed }) || len(tables) != 3 {
			t.Fatalf("left: %+v", tables)
		}
	})
}

func TestTheStepsFollowEachOther(t *testing.T) {
	onBoth(t, func(t *testing.T, _ *gorm.DB, r Repository) {
		end := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
		if _, err := r.End(ctx); !errors.Is(err, ErrPhase) {
			t.Fatalf("End while off = %v", err)
		}
		if err := r.Describe(ctx, "x", nil); !errors.Is(err, ErrPhase) {
			t.Fatalf("Describe while off = %v", err)
		}
		m, err := r.Begin(ctx, model.ServerMaintenance{Message: "one", Release: "v1"})
		must(t, err)
		if _, err := r.Begin(ctx, model.ServerMaintenance{}); !errors.Is(err, ErrPhase) {
			t.Fatalf("Begin twice = %v", err)
		}
		if err := r.Shut(ctx, m.Round+1); !errors.Is(err, ErrPhase) {
			t.Fatalf("Shut of another round = %v", err)
		}
		if err := r.Reguard(ctx); !errors.Is(err, ErrPhase) {
			t.Fatalf("Reguard while closing = %v", err)
		}
		must(t, r.Arrive(ctx, model.ServerMaintenanceInstance{ID: "a", Name: "one", Round: m.Round}))
		must(t, r.Drained(ctx, "a", m.Round))
		must(t, r.Shut(ctx, m.Round))
		must(t, r.Arrive(ctx, model.ServerMaintenanceInstance{ID: "b", Name: "two", Round: m.Round}))
		seen, err := r.Instances(ctx, m.Round)
		if err != nil || len(seen) != 2 || seen[0].DrainedAt == nil || seen[1].DrainedAt != nil {
			t.Fatalf("Instances = %+v, %v", seen, err)
		}
		must(t, r.Describe(ctx, "two", &end))
		if got, _ := r.State(ctx); got.Message != "two" || got.EndsAt == nil || !got.EndsAt.Equal(end) || got.Release != "v1" || got.Phase != PhaseOn {
			t.Fatalf("State = %+v", got)
		}
		_, err = r.End(ctx)
		must(t, err)
		// Guards of the first round may be left; the second works the same.
		next, err := r.Begin(ctx, model.ServerMaintenance{})
		must(t, err)
		if next.Round != m.Round+1 {
			t.Fatalf("round %d after %d", next.Round, m.Round)
		}
		if seen, _ := r.Instances(ctx, m.Round); len(seen) != 0 {
			t.Fatalf("the last round's servers are left: %+v", seen)
		}
		if clean, err := r.Clean(ctx); clean != (r.(*repository).db.Conn(ctx).Name() != "postgres") && !errors.Is(err, ErrPhase) {
			t.Fatalf("Clean while closing = %v, %v", clean, err)
		}
		must(t, r.Shut(ctx, next.Round))
		if names, err := r.Unguarded(ctx); err != nil || len(names) != 0 {
			t.Fatalf("Unguarded = %v, %v", names, err)
		}
	})
}

func TestATableMadeMeanwhileIsGuarded(t *testing.T) {
	onBoth(t, func(t *testing.T, db *gorm.DB, r Repository) {
		begun(t, r)
		must(t, r.Reguard(ctx)) // nothing to do
		must(t, db.Exec("CREATE TABLE late (id integer)").Error)
		if db.Name() == "postgres" {
			// As a copy brought over without its triggers' function would be.
			must(t, db.Exec(pgLetThrough).Error)
			must(t, db.Exec(`ALTER TABLE "Odd notes" DISABLE TRIGGER ALL`).Error)
		}
		names, err := r.Unguarded(ctx)
		if err != nil || !slices.Contains(names, "late") {
			t.Fatalf("Unguarded = %v, %v", names, err)
		}
		must(t, r.Reguard(ctx))
		if names, err := r.Unguarded(ctx); err != nil || len(names) != 0 {
			t.Fatalf("Unguarded = %v, %v", names, err)
		}
		if err := db.Exec("INSERT INTO late (id) VALUES (1)").Error; !errors.Is(err, dataerr.ErrMaintenance) {
			t.Fatalf("a write to it = %v", err)
		}
	})
}

func TestStateBeforeItsTable(t *testing.T) {
	db := open(t, sqlite.Open(filepath.Join(t.TempDir(), "m.db")))
	r := New(gormConn{db})
	if m, err := r.State(ctx); err != nil || m.Phase != PhaseOff {
		t.Fatalf("State = %+v, %v", m, err)
	}
	if pg := postgresDB(t); pg.Exec("DROP TABLE _server_maintenance").Error == nil {
		if m, err := New(gormConn{pg}).State(ctx); err != nil || m.Phase != PhaseOff {
			t.Fatalf("on Postgres: %+v, %v", m, err)
		}
	}
	pool, _ := db.DB()
	_ = pool.Close()
	if _, err := r.State(ctx); err == nil {
		t.Fatal("a database that is away says maintenance is off")
	}
	for name, f := range map[string]func() error{
		"Shut":      func() error { return r.Shut(ctx, 1) },
		"Reguard":   func() error { return r.Reguard(ctx) },
		"End":       func() error { _, err := r.End(ctx); return err },
		"Unguarded": func() error { _, err := r.Unguarded(ctx); return err },
	} {
		if f() == nil {
			t.Errorf("%s passed with no database", name)
		}
	}
}

// An open write is waited for: nothing written before may land after.
func TestPostgresWaitsForAWriteStillOpen(t *testing.T) {
	db := postgresDB(t)
	r := New(gormConn{db})
	must(t, db.Create(&note{1, "a"}).Error)
	open := db.Begin()
	must(t, open.Create(&note{ID: 5}).Error)
	// One with an older view of the data, which has written nothing yet.
	old := db.Begin(&sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	must(t, old.Find(&[]model.ServerMaintenance{}).Error)

	m, err := r.Begin(ctx, model.ServerMaintenance{})
	must(t, err)
	if err := r.Shut(ctx, m.Round); !errors.Is(err, ErrBusy) || !strings.Contains(err.Error(), "Odd notes") {
		t.Fatalf("Shut with a write open = %v", err)
	}
	if got, _ := r.State(ctx); got.Phase != PhaseClosing {
		t.Fatalf("phase %s with a write open", got.Phase)
	}
	must(t, open.Commit().Error)
	must(t, r.Shut(ctx, m.Round))
	if err := old.Create(&note{ID: 6}).Error; !errors.Is(err, dataerr.ErrMaintenance) {
		t.Fatalf("a write with an older view = %v", err)
	}
	old.Rollback()
	if got := notes(t, db); got != "[{1 a} {5 }]" {
		t.Fatalf("notes = %s", got)
	}
}

// A dump holds every table for as long as it reads: switching off waits for
// nobody.
func TestPostgresEndsWhileADumpReads(t *testing.T) {
	db := postgresDB(t)
	r := New(gormConn{db})
	begun(t, r)
	dump := db.Begin(&sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	must(t, dump.Find(&[]note{}).Error)
	began := time.Now()
	_, err := r.End(ctx)
	must(t, err)
	if took := time.Since(began); took > time.Second {
		t.Fatalf("End took %v", took)
	}
	must(t, db.Create(&note{ID: 1}).Error)
	if clean, err := r.Clean(ctx); err != nil || clean {
		t.Fatalf("Clean while a dump reads = %v, %v", clean, err)
	}
	must(t, dump.Commit().Error)
	if clean, err := r.Clean(ctx); err != nil || !clean {
		t.Fatalf("Clean = %v, %v", clean, err)
	}
}

// Whichever statement fails, the step says so and leaves nothing half done:
// run again, it does its work.
func TestEveryStatementMayFail(t *testing.T) {
	onBoth(t, func(t *testing.T, db *gorm.DB, r Repository) {
		broken := errors.New("broken")
		left, armed := 0, false
		fail := func(tx *gorm.DB) {
			if !armed {
				return
			}
			if left--; left < 0 {
				_ = tx.AddError(broken)
			}
		}
		on := db.Callback()
		must(t, errors.Join(
			on.Raw().Before("*").Register("fail", fail), on.Query().Before("*").Register("fail", fail), on.Row().Before("*").Register("fail", fail),
			on.Create().Before("*").Register("fail", fail), on.Update().Before("*").Register("fail", fail), on.Delete().Before("*").Register("fail", fail)))
		// sweep runs step with its first statement failing, then its second,
		// and so on until all of them pass.
		sweep := func(name string, step func() error) {
			t.Helper()
			for n := 0; n < 200; n++ {
				left, armed = n, true
				err := step()
				spent := left < 0
				armed = false
				if err == nil {
					if spent {
						t.Errorf("%s passed for done with its statement %d failing", name, n+1)
					}
					return
				}
				if !errors.Is(err, broken) {
					t.Fatalf("%s, statement %d: %v", name, n+1, err)
				}
			}
			t.Fatalf("%s never passed", name)
		}
		var m model.ServerMaintenance
		sweep("Begin", func() (err error) { m, err = r.Begin(ctx, model.ServerMaintenance{}); return err })
		sweep("Arrive", func() error { return r.Arrive(ctx, model.ServerMaintenanceInstance{ID: "a", Round: m.Round}) })
		sweep("Drained", func() error { return r.Drained(ctx, "a", m.Round) })
		sweep("Instances", func() error { _, err := r.Instances(ctx, m.Round); return err })
		sweep("Shut", func() error { return r.Shut(ctx, m.Round) })
		must(t, db.WithContext(writepass.WithAdmin(ctx)).Exec("CREATE TABLE late (id integer)").Error)
		sweep("Reguard", func() error { return r.Reguard(ctx) })
		sweep("Unguarded", func() error { _, err := r.Unguarded(ctx); return err })
		sweep("End", func() error { _, err := r.End(ctx); return err })
		sweep("Clean", func() error { _, err := r.Clean(ctx); return err })
		sweep("State", func() error { _, err := r.State(ctx); return err })
	})
}

// It may end between any two steps of putting the guards on: what is left
// lets everything through.
func TestPostgresEndsWhileItIsGuarded(t *testing.T) {
	db := postgresDB(t)
	r := New(gormConn{db})
	left := -1
	end := func(*gorm.DB) {
		if left--; left == -1 {
			_, _ = r.End(ctx) // held up by the step it would cross
		}
	}
	must(t, errors.Join(db.Callback().Raw().Before("*").Register("end", end), db.Callback().Query().Before("*").Register("end", end)))
	for n := range 60 {
		m, err := r.Begin(ctx, model.ServerMaintenance{})
		must(t, err)
		left = n
		err = r.Shut(ctx, m.Round)
		all := left >= 0
		left = -1
		if err != nil && !errors.Is(err, ErrPhase) {
			t.Fatalf("ended at statement %d: %v", n+1, err)
		}
		if _, err := r.End(ctx); err != nil && !errors.Is(err, ErrPhase) {
			t.Fatal(err)
		}
		must(t, db.Create(&note{Text: "x"}).Error)
		if all {
			return
		}
	}
	t.Fatal("it never got to the last statement")
}
