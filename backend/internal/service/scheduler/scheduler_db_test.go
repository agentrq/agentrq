// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package scheduler

import (
	"bytes"
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
	mock_pubsub "github.com/agentrq/agentrq/backend/internal/service/mocks/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/glebarez/sqlite"
	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// These tests run every backend instance's scheduler against one real
// database, which is the only place the duplicate-run guarantees live. They
// use SQLite, and Postgres too when AGENTRQ_TEST_POSTGRES_DSN names a
// throwaway database: its task tables are dropped and recreated.

type testConn struct{ db *gorm.DB }

func (c testConn) Conn(context.Context) *gorm.DB { return c.db }
func (c testConn) Close(context.Context)         {}

type dialect struct {
	name string
	// sqlLogs is what GORM logged on any of its connections: a losing
	// instance must leave nothing here either.
	sqlLogs *bytes.Buffer
	// open returns a new connection to the same database each call, so each
	// instance has its own pool, as separate processes would.
	open func(t *testing.T) *gorm.DB
}

func dialects(t *testing.T) []dialect {
	t.Helper()
	// One file per test, with the pragmas the app adds to a file DSN.
	path := filepath.Join(t.TempDir(), "agentrq.db")
	sqliteLogs := &bytes.Buffer{}
	ds := []dialect{{name: "sqlite", sqlLogs: sqliteLogs, open: func(t *testing.T) *gorm.DB {
		return openDB(t, sqlite.Open("file:"+path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"), sqliteLogs)
	}}}
	if dsn := os.Getenv("AGENTRQ_TEST_POSTGRES_DSN"); dsn != "" {
		pgLogs := &bytes.Buffer{}
		ds = append(ds, dialect{name: "postgres", sqlLogs: pgLogs, open: func(t *testing.T) *gorm.DB {
			return openDB(t, postgres.Open(dsn), pgLogs)
		}})
	} else {
		t.Log("AGENTRQ_TEST_POSTGRES_DSN is not set; running on SQLite only")
	}
	return ds
}

func openDB(t *testing.T, d gorm.Dialector, sqlLogs *bytes.Buffer) *gorm.DB {
	t.Helper()
	// TranslateError, as the app opens its connections: it is what turns
	// either driver's unique violation into gorm.ErrDuplicatedKey. The logger
	// is the app's default one, which prints every failed statement.
	db, err := gorm.Open(d, &gorm.Config{
		TranslateError: true,
		Logger: logger.New(log.New(zerolog.SyncWriter(sqlLogs), "", 0), logger.Config{
			SlowThreshold: time.Hour, LogLevel: logger.Warn, IgnoreRecordNotFoundError: true,
		}),
	})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

var taskTables = []any{&model.Workspace{}, &model.MergedWorkspace{}, &model.Task{}, &model.TaskStateTransition{}, &model.TaskLatency{}}

// freshDB empties the task tables and migrates them as the app does.
func freshDB(t *testing.T, d dialect) *gorm.DB {
	t.Helper()
	db := d.open(t)
	if err := db.Migrator().DropTable(taskTables...); err != nil {
		t.Fatalf("drop tables: %v", err)
	}
	if err := db.AutoMigrate(taskTables...); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// lateCheck is an instance whose "is a run already waiting?" check ran before
// the other instance's write landed: the interleaving the check cannot stop.
type lateCheck struct{ base.Repository }

func (lateCheck) SystemCheckTaskExists(context.Context, int64, int64, string) (bool, error) {
	return false, nil
}

// instance is one backend's scheduler, with its own connection and node ID,
// counting what it publishes.
type instance struct {
	s         *scheduler
	published atomic.Int32
}

func newInstance(t *testing.T, ctrl *gomock.Controller, repo base.Repository, node uint16, bus *eventbus.Bus) *instance {
	t.Helper()
	ids, err := idgen.New(node)
	if err != nil {
		t.Fatalf("idgen: %v", err)
	}
	in := &instance{}
	ps := mock_pubsub.NewMockService(ctrl)
	ps.EXPECT().Publish(gomock.Any(), gomock.Any()).DoAndReturn(func(context.Context, pubsub.PublishRequest) (*pubsub.PublishResponse, error) {
		in.published.Add(1)
		return &pubsub.PublishResponse{}, nil
	}).AnyTimes()
	in.s = New(repo, ids, bus, ps, nil).(*scheduler)
	return in
}

func seedTemplate(t *testing.T, db *gorm.DB, id int64, schedule string) model.Task {
	t.Helper()
	tmpl := model.Task{
		ID: id, CreatedAt: time.Now(), UpdatedAt: time.Now(), UserID: 1, WorkspaceID: 10,
		CreatedBy: "human", Assignee: "agent", Status: "cron", Title: "nightly", Body: "run it", CronSchedule: schedule,
	}
	if _, err := base.New(testConn{db}).CreateTask(context.Background(), tmpl); err != nil {
		t.Fatalf("seed template: %v", err)
	}
	return tmpl
}

func drain(ch chan []byte) []string {
	var out []string
	for {
		select {
		case line := <-ch:
			out = append(out, string(line))
		default:
			return out
		}
	}
}

func TestTwoInstancesRecurringRun(t *testing.T) {
	for _, d := range dialects(t) {
		t.Run(d.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			db := freshDB(t, d)
			bus := eventbus.New()
			sse := bus.Subscribe(10, monoflake.ID(1).String(), monoflake.ID(1).String())
			logs := captureLogs(t)
			tmpl := seedTemplate(t, db, 1, "0 9 * * *")

			a := newInstance(t, ctrl, base.New(testConn{db}), 1, bus)
			b := newInstance(t, ctrl, lateCheck{base.New(testConn{d.open(t)})}, 2, bus)
			a.s.spawn(context.Background(), tmpl, spawnAt)
			b.s.spawn(context.Background(), tmpl, spawnAt)

			var children []model.Task
			db.Where("parent_id = ?", tmpl.ID).Find(&children)
			if len(children) != 1 {
				t.Fatalf("expected exactly one run, got %d", len(children))
			}
			if a.published.Load() != 1 || b.published.Load() != 0 {
				t.Errorf("expected only the winner to publish, got a=%d b=%d", a.published.Load(), b.published.Load())
			}
			if events := drain(sse); len(events) != 1 {
				t.Errorf("expected one SSE event, got %d: %v", len(events), events)
			}
			if strings.Contains(logs.String(), `"level":"error"`) || d.sqlLogs.Len() != 0 {
				t.Errorf("losing the race was logged as an error: %s%s", logs.String(), d.sqlLogs.String())
			}
		})
	}
}

// Both instances really at once, many times over: whichever wins, each minute
// has one run and one announcement.
func TestTwoInstancesRecurringRunConcurrently(t *testing.T) {
	const runs = 20
	for _, d := range dialects(t) {
		t.Run(d.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			db := freshDB(t, d)
			bus := eventbus.New()
			logs := captureLogs(t)
			a := newInstance(t, ctrl, lateCheck{base.New(testConn{db})}, 1, bus)
			b := newInstance(t, ctrl, lateCheck{base.New(testConn{d.open(t)})}, 2, bus)

			for i := range runs {
				tmpl := seedTemplate(t, db, int64(i+1), "0 9 * * *")
				var wg sync.WaitGroup
				for _, in := range []*instance{a, b} {
					wg.Go(func() { in.s.spawn(context.Background(), tmpl, spawnAt) })
				}
				wg.Wait()
			}

			var count int64
			db.Model(&model.Task{}).Where("parent_id <> 0").Count(&count)
			if count != runs {
				t.Errorf("expected %d runs, got %d", runs, count)
			}
			if got := a.published.Load() + b.published.Load(); got != runs {
				t.Errorf("expected %d announcements, got %d", runs, got)
			}
			if strings.Contains(logs.String(), `"level":"error"`) || d.sqlLogs.Len() != 0 {
				t.Errorf("losing the race was logged as an error: %s%s", logs.String(), d.sqlLogs.String())
			}
		})
	}
}

// A one-time task filed under a schedule of another workspace is no run of it:
// both start in one minute, whichever is first.
func TestOneTimeTaskUnderAScheduleLeavesItsRun(t *testing.T) {
	for _, d := range dialects(t) {
		for _, first := range []string{"schedule", "one-time"} {
			t.Run(d.name+"/"+first+" first", func(t *testing.T) {
				db := freshDB(t, d)
				schedule := seedTemplate(t, db, 1, "* * * * *")
				once := seedTemplate(t, db, 2, "0 9 1 1 *")
				once.ParentID, once.WorkspaceID = schedule.ID, 20
				if err := db.Select("ParentID", "WorkspaceID").Updates(&once).Error; err != nil {
					t.Fatal(err)
				}
				order := []model.Task{schedule, once}
				if first == "one-time" {
					order = []model.Task{once, schedule}
				}
				in := newInstance(t, gomock.NewController(t), base.New(testConn{db}), 1, eventbus.New())
				for _, task := range order {
					in.s.spawn(context.Background(), task, spawnAt)
				}

				var runs, started int64
				db.Model(&model.Task{}).Where("parent_id = ? AND id <> ?", schedule.ID, once.ID).Count(&runs)
				db.Model(&model.Task{}).Where("id = ? AND status = ?", once.ID, "notstarted").Count(&started)
				if runs != 1 || started != 1 {
					t.Errorf("the schedule made %d runs and the one-time task started %d times, want one each", runs, started)
				}
			})
		}
	}
}

// An open task filed under a schedule, in its workspace, holds the next run
// back as an open run does; once it is closed, the schedule goes on.
func TestOpenTaskFiledUnderAScheduleHoldsItsRunBack(t *testing.T) {
	for _, d := range dialects(t) {
		for _, status := range []string{"notstarted", "ongoing"} {
			t.Run(d.name+"/"+status, func(t *testing.T) {
				db := freshDB(t, d)
				schedule := seedTemplate(t, db, 1, "* * * * *")
				// Dated off the minute, as a person or an agent files one.
				filed := model.Task{ID: 2, UserID: 1, WorkspaceID: 10, ParentID: schedule.ID, Status: status, CreatedAt: spawnAt.Add(-90*time.Second + time.Millisecond)}
				if err := db.Create(&filed).Error; err != nil {
					t.Fatal(err)
				}
				in := newInstance(t, gomock.NewController(t), base.New(testConn{db}), 1, eventbus.New())
				runs := func() (n int64) {
					in.s.spawn(context.Background(), schedule, spawnAt)
					db.Model(&model.Task{}).Where("parent_id = ? AND id <> ?", schedule.ID, filed.ID).Count(&n)
					return n
				}

				if n := runs(); n != 0 {
					t.Errorf("%d runs while the filed task is open, want it to hold the schedule back", n)
				}
				if err := db.Model(&filed).Update("status", "completed").Error; err != nil {
					t.Fatal(err)
				}
				if n := runs(); n != 1 {
					t.Errorf("%d runs once the filed task is closed, want 1", n)
				}
			})
		}
	}
}

// A one-time task starts at its minute, whatever is filed under it. One whose
// minute has passed is left as it is: no later tick makes up for it.
func TestOneTimeTaskStartsWhateverIsFiledUnderIt(t *testing.T) {
	for _, d := range dialects(t) {
		t.Run(d.name, func(t *testing.T) {
			db := freshDB(t, d)
			once := seedTemplate(t, db, 1, "0 9 1 1 *")
			missed := seedTemplate(t, db, 2, time.Now().UTC().AddDate(0, 0, -1).Format("4 15 2 1 *"))
			for i, status := range []string{"notstarted", "ongoing"} {
				filed := model.Task{ID: int64(10 + i), UserID: 1, WorkspaceID: 10, ParentID: once.ID, Status: status, CreatedAt: spawnAt.Add(-time.Hour + time.Duration(i+1)*time.Millisecond)}
				if err := db.Create(&filed).Error; err != nil {
					t.Fatal(err)
				}
			}
			in := newInstance(t, gomock.NewController(t), base.New(testConn{db}), 1, eventbus.New())
			in.s.spawn(context.Background(), once, spawnAt)
			in.s.tick(context.Background())

			for id, want := range map[int64]string{once.ID: "notstarted", missed.ID: "cron"} {
				var got model.Task
				if err := db.First(&got, id).Error; err != nil || got.Status != want {
					t.Errorf("task %d is %q, %v, want %q", id, got.Status, err, want)
				}
			}
		})
	}
}

func TestTwoInstancesOneTimeRun(t *testing.T) {
	for _, d := range dialects(t) {
		t.Run(d.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			db := freshDB(t, d)
			bus := eventbus.New()
			sse := bus.Subscribe(10, monoflake.ID(1).String(), monoflake.ID(1).String())
			tmpl := seedTemplate(t, db, 1, "0 9 1 1 *")

			a := newInstance(t, ctrl, base.New(testConn{db}), 1, bus)
			b := newInstance(t, ctrl, lateCheck{base.New(testConn{d.open(t)})}, 2, bus)
			// b still holds the template as it listed it, in cron.
			a.s.spawn(context.Background(), tmpl, spawnAt)
			b.s.spawn(context.Background(), tmpl, spawnAt)

			var tasks []model.Task
			db.Find(&tasks)
			if len(tasks) != 1 {
				t.Fatalf("expected the template alone, no child, got %d tasks", len(tasks))
			}
			got := tasks[0]
			if got.ID != tmpl.ID || got.Status != "notstarted" || got.CronSchedule != "" {
				t.Errorf("expected task %d notstarted with no schedule, got id=%d status=%q schedule=%q", tmpl.ID, got.ID, got.Status, got.CronSchedule)
			}
			if !got.CreatedAt.Equal(spawnAt) {
				t.Errorf("expected created at the scheduled minute %v, got %v", spawnAt, got.CreatedAt)
			}
			if a.published.Load() != 1 || b.published.Load() != 0 {
				t.Errorf("expected only the winner to publish, got a=%d b=%d", a.published.Load(), b.published.Load())
			}
			if d.sqlLogs.Len() != 0 {
				t.Errorf("losing the race was logged: %s", d.sqlLogs.String())
			}
			events := drain(sse)
			if len(events) != 1 || !strings.Contains(events[0], `"type":"task.updated"`) {
				t.Errorf("expected one task.updated event, got %v", events)
			}

			history, err := base.New(testConn{db}).ListTaskStateTransitions(context.Background(), tmpl.ID)
			if err != nil {
				t.Fatalf("list transitions: %v", err)
			}
			if len(history) != 2 || history[1].FromState != model.TaskStateFromStatus("cron") || history[1].ToState != model.TaskStateFromStatus("notstarted") {
				t.Errorf("expected history cron then cron→notstarted once, got %+v", history)
			}
		})
	}
}

func TestTwoInstancesOneTimeRunConcurrently(t *testing.T) {
	const runs = 20
	for _, d := range dialects(t) {
		t.Run(d.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			db := freshDB(t, d)
			bus := eventbus.New()
			a := newInstance(t, ctrl, lateCheck{base.New(testConn{db})}, 1, bus)
			b := newInstance(t, ctrl, lateCheck{base.New(testConn{d.open(t)})}, 2, bus)

			for i := range runs {
				tmpl := seedTemplate(t, db, int64(i+1), "0 9 1 1 *")
				var wg sync.WaitGroup
				for _, in := range []*instance{a, b} {
					wg.Go(func() { in.s.spawn(context.Background(), tmpl, spawnAt) })
				}
				wg.Wait()
			}

			var started int64
			db.Model(&model.Task{}).Where("status = ?", "notstarted").Count(&started)
			if started != runs {
				t.Errorf("expected %d started tasks, got %d", runs, started)
			}
			if got := a.published.Load() + b.published.Load(); got != runs {
				t.Errorf("expected %d announcements, got %d", runs, got)
			}
		})
	}
}

// The index is added to databases that already hold tasks: many with no
// parent created at the same instant, and runs of a cron at distinct times.
func TestCronRunIndexOnExistingData(t *testing.T) {
	for _, d := range dialects(t) {
		t.Run(d.name, func(t *testing.T) {
			db := freshDB(t, d)
			// Plain SQL: GORM's DropIndex builds invalid SQL on Postgres.
			if err := db.Exec("DROP INDEX idx_tasks_cron_run").Error; err != nil {
				t.Fatalf("drop index: %v", err)
			}
			at := spawnAt
			rows := []model.Task{
				{ID: 1, CreatedAt: at, Status: "notstarted"},
				{ID: 2, CreatedAt: at, Status: "notstarted"},
				{ID: 3, CreatedAt: at, Status: "cron", CronSchedule: "0 9 * * *"},
				{ID: 4, CreatedAt: at.Add(time.Hour), ParentID: 3, Status: "completed"},
				{ID: 5, CreatedAt: at.Add(25 * time.Hour), ParentID: 3, Status: "notstarted"},
			}
			if err := db.Create(&rows).Error; err != nil {
				t.Fatalf("seed: %v", err)
			}

			if err := db.AutoMigrate(&model.Task{}); err != nil {
				t.Fatalf("migrate existing data: %v", err)
			}
			if !db.Migrator().HasIndex(&model.Task{}, "idx_tasks_cron_run") {
				t.Fatal("expected idx_tasks_cron_run after migrating")
			}

			if err := db.Create(&model.Task{ID: 6, CreatedAt: at}).Error; err != nil {
				t.Errorf("a task with no parent must not be constrained: %v", err)
			}
			err := db.Create(&model.Task{ID: 7, CreatedAt: at.Add(time.Hour), ParentID: 3}).Error
			if !errors.Is(err, gorm.ErrDuplicatedKey) {
				t.Errorf("expected a second run of the same minute refused as a duplicate, got %v", err)
			}
		})
	}
}

// A stored schedule that cannot be read holds up neither the scheduler nor the
// schedules behind it, and is told of once, until it is another one.
func TestAnUnreadableScheduleIsSkippedAndToldOfOnce(t *testing.T) {
	for _, d := range dialects(t) {
		t.Run(d.name, func(t *testing.T) {
			db := freshDB(t, d)
			logs := captureLogs(t)
			for i, spec := range []string{"TZ=", "CRON_TZ=", "TZ=Europe/Berlin", "nonsense"} {
				seedTemplate(t, db, int64(i+1), spec)
			}
			good := seedTemplate(t, db, 9, "* * * * *")
			in := newInstance(t, gomock.NewController(t), base.New(testConn{db}), 1, eventbus.New())
			told := func() int { return strings.Count(logs.String(), "scheduler: skipped a schedule that cannot be read") }

			for range 3 {
				in.s.tick(context.Background())
			}
			var runs int64
			db.Model(&model.Task{}).Where("parent_id = ?", good.ID).Count(&runs)
			if runs != 1 {
				t.Errorf("the schedule behind them made %d runs, want 1", runs)
			}
			if n := told(); n != 4 {
				t.Errorf("told %d times of 4 schedules over 3 ticks, want once each:\n%s", n, logs)
			}
			if !strings.Contains(logs.String(), "a time zone must be followed by 5 fields") || strings.Contains(logs.String(), "panic") {
				t.Errorf("the log does not say why, or tells of a panic:\n%s", logs)
			}

			// Changed to another that cannot be read, it is told of again.
			if err := db.Model(&model.Task{}).Where("id = ?", 1).Update("cron_schedule", "TZ=UTC").Error; err != nil {
				t.Fatal(err)
			}
			for range 2 {
				in.s.tick(context.Background())
			}
			if n := told(); n != 5 {
				t.Errorf("told %d times after one changed, want 5", n)
			}
		})
	}
}

// A run is its schedule's people's, and a paused schedule makes none.
func TestARunIsItsSchedulesPeoples(t *testing.T) {
	for _, d := range dialects(t) {
		t.Run(d.name, func(t *testing.T) {
			db := freshDB(t, d)
			tmpl := seedTemplate(t, db, 1, "0 9 * * *")
			tmpl.MadeForUserID, tmpl.ChangedForUserID = 7, 8
			a := newInstance(t, gomock.NewController(t), base.New(testConn{db}), 1, eventbus.New())
			a.s.spawn(context.Background(), tmpl, spawnAt)
			var runs []model.Task
			if err := db.Where("parent_id = ?", tmpl.ID).Find(&runs).Error; err != nil || len(runs) != 1 {
				t.Fatalf("%d runs, %v, want 1", len(runs), err)
			}
			if runs[0].MadeForUserID != 7 || runs[0].ChangedForUserID != 8 {
				t.Errorf("the run is %d's and %d's, want 7 and 8", runs[0].MadeForUserID, runs[0].ChangedForUserID)
			}

			if err := db.Model(&model.Task{}).Where("1 = 1").UpdateColumn("status", "paused").Error; err != nil {
				t.Fatal(err)
			}
			a.s.spawn(context.Background(), tmpl, spawnAt.Add(24*time.Hour))
			var n int64
			if err := db.Model(&model.Task{}).Where("parent_id = ?", tmpl.ID).Count(&n).Error; err != nil || n != 1 {
				t.Errorf("%d runs, %v, want no other of a paused schedule", n, err)
			}
		})
	}
}
