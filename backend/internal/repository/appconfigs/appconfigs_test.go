// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package appconfigs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// gormConn is a DBConn on one *gorm.DB.
type gormConn struct{ db *gorm.DB }

func (c gormConn) Conn(context.Context) *gorm.DB { return c.db }
func (c gormConn) Close(context.Context)         {}

func open(t *testing.T, dialector gorm.Dialector) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(dialector, &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

func migrated(t *testing.T, db *gorm.DB) *gorm.DB {
	t.Helper()
	if err := db.AutoMigrate(&model.AppConfiguration{}, &model.AppConfigurationHistory{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// sqliteDB is opened as the server opens one: transactions start immediate.
func sqliteDB(t *testing.T) *gorm.DB {
	t.Helper()
	return migrated(t, open(t, sqlite.Open("file:"+filepath.Join(t.TempDir(), "configs.db")+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_txlock=immediate")))
}

// postgresDB is a new migrated database on AGENTRQ_TEST_POSTGRES_DSN's
// server, dropped when the test ends; or a skip.
func postgresDB(t *testing.T) *gorm.DB {
	t.Helper()
	server := os.Getenv("AGENTRQ_TEST_POSTGRES_DSN")
	if server == "" {
		t.Skip("AGENTRQ_TEST_POSTGRES_DSN is not set")
	}
	admin := open(t, postgres.Open(server))
	name := fmt.Sprintf("app_configs_%d", time.Now().UnixNano())
	if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
		t.Fatalf("create database: %v", err)
	}
	t.Cleanup(func() { admin.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)") })
	return migrated(t, open(t, postgres.Open(server+" dbname="+name)))
}

// onBoth runs test on SQLite, and on Postgres when the server is set.
func onBoth(t *testing.T, test func(t *testing.T, db *gorm.DB)) {
	t.Run("sqlite", func(t *testing.T) { test(t, sqliteDB(t)) })
	t.Run("postgres", func(t *testing.T) { test(t, postgresDB(t)) })
}

var at = time.Date(2026, 12, 24, 6, 0, 0, 0, time.UTC)

func smtp(val string) model.AppConfiguration {
	return model.AppConfiguration{ConfigKey: "smtp", Val: val, Nonce: "n"}
}

func version(reason string) model.AppConfigurationHistory {
	return model.AppConfigurationHistory{Val: []byte(`{"smtp":{}}`), OverriddenAt: at, OverriddenBy: 7, OverrideReason: reason}
}

func mustList(t *testing.T, r Repository) []model.AppConfiguration {
	t.Helper()
	rows, err := r.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func versions(t *testing.T, r Repository) []int64 {
	t.Helper()
	rows, err := r.Histories(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var out []int64
	for _, h := range rows {
		out = append(out, h.Version)
	}
	return out
}

func TestReplaceKeepsTheVersionItReplaced(t *testing.T) {
	onBoth(t, func(t *testing.T, db *gorm.DB) {
		r, ctx := New(gormConn{db}), context.Background()
		db.Create(&[]model.AppConfiguration{smtp("a"), {ConfigKey: "app", Val: "x", Nonce: "n"}})
		start := mustList(t, r)
		if len(start) != 2 || start[0].ConfigKey != "app" || start[1] != smtp("a") {
			t.Fatalf("List = %+v", start)
		}

		if ok, err := r.Replace(ctx, start, []model.AppConfiguration{smtp("b")}, version("why"), 25); !ok || err != nil {
			t.Fatalf("Replace = %v, %v", ok, err)
		}
		if rows := mustList(t, r); rows[1] != smtp("b") || rows[0] != start[0] {
			t.Fatalf("the config is %+v", rows)
		}
		list, err := r.Histories(ctx)
		if err != nil || len(list) != 1 {
			t.Fatalf("Histories = %+v, %v", list, err)
		}
		if h := list[0]; h.Version != 1 || h.Val != nil || !h.OverriddenAt.Equal(at) || h.OverriddenBy != 7 || h.OverrideReason != "why" {
			t.Errorf("Histories = %+v", h)
		}
		if h, err := r.History(ctx, 1); err != nil || h == nil || string(h.Val) != `{"smtp":{}}` {
			t.Errorf("History = %+v, %v", h, err)
		}
		if h, err := r.History(ctx, 2); err != nil || h != nil {
			t.Errorf("History of a version never written = %+v, %v", h, err)
		}

		// The config is no longer what the caller read.
		if ok, err := r.Replace(ctx, start, []model.AppConfiguration{smtp("c")}, version("stale"), 25); ok || err != nil {
			t.Fatalf("a stale Replace = %v, %v", ok, err)
		}
		if rows := mustList(t, r); rows[1] != smtp("b") || len(versions(t, r)) != 1 {
			t.Errorf("a stale Replace wrote: %+v", rows)
		}
	})
}

func TestReplaceKeepsTheNewestVersions(t *testing.T) {
	onBoth(t, func(t *testing.T, db *gorm.DB) {
		r, ctx := New(gormConn{db}), context.Background()
		db.Create(&[]model.AppConfiguration{smtp("0")})
		for i := range 5 {
			if ok, err := r.Replace(ctx, mustList(t, r), []model.AppConfiguration{smtp(fmt.Sprint(i + 1))}, version("why"), 3); !ok || err != nil {
				t.Fatalf("Replace %d = %v, %v", i, ok, err)
			}
		}
		if got := versions(t, r); !slices.Equal(got, []int64{5, 4, 3}) {
			t.Errorf("kept %v", got)
		}
	})
}

// A start waits for a save under way, and sees the rows it added too.
func TestAChangeSeesTheRowsASaveAdds(t *testing.T) {
	onBoth(t, func(t *testing.T, db *gorm.DB) {
		r, ctx := New(gormConn{db}), context.Background()
		db.Create(&[]model.AppConfiguration{smtp("0")})
		saving := make(chan struct{})
		if err := db.Callback().Create().Before("gorm:create").Register("hold", func(tx *gorm.DB) {
			if _, ok := tx.Statement.Dest.(*model.AppConfigurationHistory); ok {
				close(saving)
				time.Sleep(200 * time.Millisecond)
			}
		}); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		wg.Go(func() {
			ok, err := r.Replace(ctx, mustList(t, r), []model.AppConfiguration{smtp("1"), {ConfigKey: "_adopted", Val: "own", Nonce: "n"}}, version("why"), 25)
			if !ok || err != nil {
				t.Errorf("Replace = %t, %v", ok, err)
			}
		})
		<-saving
		if err := r.Change(ctx, func(rows []model.AppConfiguration) ([]model.AppConfiguration, error) {
			if len(rows) != 2 {
				t.Errorf("the start sees %+v", rows)
			}
			return nil, nil
		}); err != nil {
			t.Errorf("Change = %v", err)
		}
		wg.Wait()
	})
}

// Saves made from the same config: one is stored, the others are told.
func TestOneOfManyReplacesAtOnceIsStored(t *testing.T) {
	onBoth(t, func(t *testing.T, db *gorm.DB) {
		r, ctx := New(gormConn{db}), context.Background()
		db.Create(&[]model.AppConfiguration{smtp("0")})
		start := mustList(t, r)
		var stored atomic.Int32
		var wg sync.WaitGroup
		for i := range 8 {
			wg.Go(func() {
				ok, err := r.Replace(ctx, start, []model.AppConfiguration{smtp(fmt.Sprint(i + 1))}, version("why"), 25)
				if err != nil {
					t.Errorf("Replace: %v", err)
				}
				if ok {
					stored.Add(1)
				}
			})
		}
		wg.Wait()
		if got := versions(t, r); stored.Load() != 1 || !slices.Equal(got, []int64{1}) {
			t.Errorf("%d stored, versions %v", stored.Load(), got)
		}
	})
}

// A reason of 255 characters fits, whatever their bytes.
func TestALongReasonFits(t *testing.T) {
	onBoth(t, func(t *testing.T, db *gorm.DB) {
		r, ctx := New(gormConn{db}), context.Background()
		reason := strings.Repeat("ş", 255)
		if ok, err := r.Replace(ctx, nil, []model.AppConfiguration{smtp("a")}, version(reason), 25); !ok || err != nil {
			t.Fatalf("Replace = %v, %v", ok, err)
		}
		if h, err := r.History(ctx, 1); err != nil || h.OverrideReason != reason {
			t.Errorf("History = %+v, %v", h, err)
		}
	})
}

// A write that fails leaves the config and its history as they were.
func TestAFailedReplaceWritesNothing(t *testing.T) {
	for name, fail := range map[string]string{
		"config":  "CREATE TRIGGER refuse BEFORE UPDATE ON _app_configurations BEGIN SELECT RAISE(ABORT, 'refused'); END",
		"history": "CREATE TRIGGER refuse BEFORE INSERT ON _app_configuration_histories BEGIN SELECT RAISE(ABORT, 'refused'); END",
		"pruning": "CREATE TRIGGER refuse BEFORE DELETE ON _app_configuration_histories BEGIN SELECT RAISE(ABORT, 'refused'); END",
	} {
		t.Run(name, func(t *testing.T) {
			db := sqliteDB(t)
			r, ctx := New(gormConn{db}), context.Background()
			db.Create(&[]model.AppConfiguration{smtp("0")})
			if ok, err := r.Replace(ctx, mustList(t, r), []model.AppConfiguration{smtp("1")}, version("why"), 1); !ok || err != nil {
				t.Fatalf("Replace = %v, %v", ok, err)
			}
			if err := db.Exec(fail).Error; err != nil {
				t.Fatal(err)
			}
			if ok, err := r.Replace(ctx, mustList(t, r), []model.AppConfiguration{smtp("2")}, version("why"), 1); ok || err == nil {
				t.Fatalf("Replace = %v, %v", ok, err)
			}
			if rows, got := mustList(t, r), versions(t, r); rows[0] != smtp("1") || !slices.Equal(got, []int64{1}) {
				t.Errorf("left %+v and versions %v", rows, got)
			}
		})
	}
}

func TestADatabaseErrorIsReturned(t *testing.T) {
	db := sqliteDB(t)
	r, ctx := New(gormConn{db}), context.Background()
	if err := db.Migrator().DropTable(&model.AppConfiguration{}, &model.AppConfigurationHistory{}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.List(ctx); err == nil {
		t.Error("List succeeded")
	}
	if ok, err := r.Replace(ctx, nil, nil, version("why"), 25); ok || err == nil {
		t.Error("Replace succeeded")
	}
	if _, err := r.Histories(ctx); err == nil {
		t.Error("Histories succeeded")
	}
	if _, err := r.History(ctx, 1); err == nil {
		t.Error("History succeeded")
	}
}

// Each caller of Change sees what the one before it wrote, a row only just
// added too, also on SQLite opened with an operator's own pragmas, whose
// transactions do not start immediate.
func TestChangesRunOneAfterTheOther(t *testing.T) {
	test := func(t *testing.T, db *gorm.DB) {
		r, ctx := New(gormConn{db}), context.Background()
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				err := r.Change(ctx, func(rows []model.AppConfiguration) ([]model.AppConfiguration, error) {
					if len(rows) == 0 {
						time.Sleep(20 * time.Millisecond)
						return []model.AppConfiguration{smtp("+")}, nil
					}
					return []model.AppConfiguration{smtp(rows[0].Val + "+")}, nil
				})
				if err != nil {
					t.Errorf("Change: %v", err)
				}
			})
		}
		wg.Wait()
		if rows := mustList(t, r); len(rows) != 1 || rows[0] != smtp("++++++++") {
			t.Errorf("the config is %+v", rows)
		}
		if got := versions(t, r); len(got) != 0 {
			t.Errorf("versions %v, want none", got)
		}
	}
	onBoth(t, test)
	t.Run("sqlite, own pragmas", func(t *testing.T) {
		test(t, migrated(t, open(t, sqlite.Open("file:"+filepath.Join(t.TempDir(), "own.db")+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"))))
	})
}

// A change that fails, on its own or at a write, writes nothing.
func TestAFailedChangeWritesNothing(t *testing.T) {
	db := sqliteDB(t)
	r, ctx := New(gormConn{db}), context.Background()
	refused := errors.New("refused")
	if err := r.Change(ctx, func([]model.AppConfiguration) ([]model.AppConfiguration, error) { return nil, refused }); err != refused {
		t.Errorf("Change = %v", err)
	}
	if err := db.Exec("CREATE TRIGGER refuse BEFORE INSERT ON _app_configurations WHEN NEW.config_key = 'smtp' BEGIN SELECT RAISE(ABORT, 'refused'); END").Error; err != nil {
		t.Fatal(err)
	}
	err := r.Change(ctx, func([]model.AppConfiguration) ([]model.AppConfiguration, error) {
		return []model.AppConfiguration{{ConfigKey: "app", Val: "x", Nonce: "n"}, smtp("a")}, nil
	})
	if err == nil || !strings.HasPrefix(err.Error(), "store config smtp: ") || len(mustList(t, r)) != 0 {
		t.Errorf("Change = %v, left %+v", err, mustList(t, r))
	}
	if err := db.Callback().Query().Before("gorm:query").Register("refuse", func(tx *gorm.DB) { tx.AddError(refused) }); err != nil {
		t.Fatal(err)
	}
	if err := r.Change(ctx, nil); err == nil || err.Error() != "read config: refused" {
		t.Errorf("Change that cannot read = %v", err)
	}
	// SQLite under Postgres's name has no such lock to take.
	named := open(t, postgresNamed{sqlite.Open(":memory:")})
	if err := New(gormConn{named}).Change(ctx, nil); err == nil || !strings.HasPrefix(err.Error(), "take the config lock: ") {
		t.Errorf("Change with no lock = %v", err)
	}
}

// postgresNamed is a SQLite database that calls itself postgres.
type postgresNamed struct{ gorm.Dialector }

func (postgresNamed) Name() string { return "postgres" }

// Unused is true until something is stored, and does not need the accounts'
// table, which an add-on may have moved.
func TestUnused(t *testing.T) {
	ctx := context.Background()
	for name, row := range map[string]any{
		"config": &model.AppConfiguration{ConfigKey: "smtp"}, "account": &model.User{ID: 1, Email: "a@example.com"}, "workspace": &model.Workspace{ID: 1, Name: "w"},
	} {
		db := sqliteDB(t)
		if _, err := New(gormConn{db}).Unused(ctx); err == nil {
			t.Fatal("no error where the workspaces can't be read")
		}
		if err := db.AutoMigrate(&model.Workspace{}, &model.MergedWorkspace{}); err != nil {
			t.Fatal(err)
		}
		if unused, err := New(gormConn{db}).Unused(ctx); err != nil || !unused {
			t.Fatalf("without the accounts' table: %v, %v", unused, err)
		}
		if err := db.AutoMigrate(&model.User{}); err != nil {
			t.Fatal(err)
		}
		if unused, err := New(gormConn{db}).Unused(ctx); err != nil || !unused {
			t.Fatalf("empty: %v, %v", unused, err)
		}
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
		if unused, err := New(gormConn{db}).Unused(ctx); err != nil || unused {
			t.Errorf("with one %s: %v, %v", name, unused, err)
		}
	}
}

// A read repeated every few seconds is not logged, failed or not.
func TestQuietReadIsNotLogged(t *testing.T) {
	db := sqliteDB(t)
	log := &traced{Interface: logger.Discard}
	db.Logger = log
	repo := New(gormConn{db})
	ctx := context.Background()
	if _, err := repo.List(Quiet(ctx)); err != nil || log.n != 0 {
		t.Fatalf("quiet read: %d logged, %v", log.n, err)
	}
	if _, err := repo.List(ctx); err != nil || log.n != 1 {
		t.Fatalf("a read: %d logged, %v", log.n, err)
	}
}

// traced counts the queries GORM is given to log.
type traced struct {
	logger.Interface
	n int
}

func (l *traced) Trace(context.Context, time.Time, func() (string, int64), error) { l.n++ }
