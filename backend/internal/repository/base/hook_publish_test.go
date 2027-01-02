// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// publishRepos are deliveryRepos with the tables a published task is kept in.
func publishRepos(t *testing.T) map[string]*repository {
	t.Helper()
	repos := deliveryRepos(t)
	tables := []any{&model.Workspace{}, &model.MergedWorkspace{}, &model.Task{}, &model.Message{}, &model.ToolCall{}, &model.TaskStateTransition{}}
	for _, r := range repos {
		db := r.db.Conn(context.Background())
		if err := db.Migrator().DropTable(tables...); err != nil {
			t.Fatal(err)
		}
		if err := db.AutoMigrate(tables...); err != nil {
			t.Fatal(err)
		}
	}
	return repos
}

func routed(t *testing.T, r *repository, id, claims int64) model.HookDelivery {
	t.Helper()
	d := delivery(id, 1, model.HookDeliveryRouted, t0)
	d.Claims, d.Pending, d.Error = int32(claims), []byte(`[]`), "an earlier failure"
	if err := r.CreateHookDelivery(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestPublishHookDeliveryStoresTheTasksWithTheMark(t *testing.T) {
	ctx := context.Background()
	for name, r := range publishRepos(t) {
		t.Run(name, func(t *testing.T) {
			tasks := func() (n int64) {
				r.db.Conn(ctx).Model(&model.Task{}).Count(&n)
				return n
			}
			task := func(id int64) model.Task {
				return model.Task{ID: id, Status: "notstarted", CreatedAt: t0, UpdatedAt: t0}
			}
			d := routed(t, r, 1, 2)

			// Claimed again since it was read: nothing is stored.
			stale := d
			stale.Claims = 1
			if err := r.PublishHookDelivery(ctx, stale, []model.Task{task(100)}); !errors.Is(err, ErrLeaseLost) || tasks() != 0 {
				t.Fatalf("stale = %v, %d tasks", err, tasks())
			}
			// A task that cannot be stored undoes the others and the mark.
			if err := r.PublishHookDelivery(ctx, d, []model.Task{task(100), task(100)}); err == nil || tasks() != 0 {
				t.Fatalf("clash = %v, %d tasks", err, tasks())
			}
			if got, _ := r.GetHookDelivery(ctx, 1); got.Status != model.HookDeliveryRouted || got.Pending == nil {
				t.Fatalf("delivery = %+v", got)
			}
			if err := r.PublishHookDelivery(ctx, d, []model.Task{task(100), task(101)}); err != nil {
				t.Fatal(err)
			}
			got, _ := r.GetHookDelivery(ctx, 1)
			var states int64
			r.db.Conn(ctx).Model(&model.TaskStateTransition{}).Count(&states)
			if got.Status != model.HookDeliveryPublished || got.Pending != nil || got.Error != "" || tasks() != 2 || states != 2 {
				t.Errorf("delivery = %+v, %d tasks, %d states", got, tasks(), states)
			}
		})
	}
}

// An event's tasks are stored together: one that cannot be leaves none.
func TestCreateTasksStoresAllOrNone(t *testing.T) {
	ctx := context.Background()
	for name, r := range publishRepos(t) {
		t.Run(name, func(t *testing.T) {
			count := func(of any) (n int64) {
				r.db.Conn(ctx).Model(of).Count(&n)
				return n
			}
			task := func(id int64) model.Task {
				return model.Task{ID: id, Status: "notstarted", CreatedAt: t0, UpdatedAt: t0}
			}
			if err := r.CreateTasks(ctx, []model.Task{task(100), task(100)}); err == nil || count(&model.Task{}) != 0 {
				t.Fatalf("clash = %v, %d tasks", err, count(&model.Task{}))
			}
			if err := r.CreateTasks(ctx, []model.Task{task(100), task(101)}); err != nil {
				t.Fatal(err)
			}
			if tasks, states := count(&model.Task{}), count(&model.TaskStateTransition{}); tasks != 2 || states != 2 {
				t.Errorf("%d tasks, %d states", tasks, states)
			}
		})
	}
}

// lostCommit is a database whose commits land and are answered with an error.
type lostCommit struct{ gorm.ConnPool }

func (p lostCommit) BeginTx(ctx context.Context, opts *sql.TxOptions) (gorm.ConnPool, error) {
	tx, err := p.ConnPool.(gorm.TxBeginner).BeginTx(ctx, opts)
	return &lostCommitTx{tx}, err
}

type lostCommitTx struct{ *sql.Tx }

func (tx *lostCommitTx) Commit() error {
	return errors.Join(errors.New("connection reset"), tx.Tx.Commit())
}

type connOf struct{ db *gorm.DB }

func (c connOf) Conn(ctx context.Context) *gorm.DB { return c.db.WithContext(ctx) }
func (connOf) Close(context.Context)               {}

// Only a commit that failed leaves in doubt whether the tasks are stored: one
// that could not be written has stored none.
func TestCreateTasksTellsAFailedCommitApart(t *testing.T) {
	ctx := context.Background()
	for name, r := range publishRepos(t) {
		t.Run(name, func(t *testing.T) {
			db := r.db.Conn(ctx).Session(&gorm.Session{NewDB: true, Context: ctx})
			db.Statement.ConnPool = lostCommit{db.Statement.ConnPool}
			if name == "sqlite" {
				// SQLite itself loses no reply, so here it stands in for a
				// database that can.
				db.Dialector = pgNamed{db.Dialector}
			}
			lost := &repository{db: connOf{db}, accounts: r.accounts}
			task := model.Task{ID: 100, Status: "notstarted", CreatedAt: t0, UpdatedAt: t0}

			if err := lost.CreateTasks(ctx, []model.Task{task}); !errors.Is(err, ErrCommit) {
				t.Fatalf("lost reply = %v", err)
			}
			if _, err := r.SystemGetTask(ctx, 100); err != nil {
				t.Errorf("the task is not stored: %v", err)
			}
			if err := lost.CreateTasks(ctx, []model.Task{task}); err == nil || errors.Is(err, ErrCommit) {
				t.Errorf("clash = %v", err)
			}
		})
	}
}

// A commit SQLite refuses stores nothing and is not in doubt. A look for its
// tasks could find them: without WAL, a reader has the commit refused and its
// transaction left open on the connection.
func TestCreateTasksRefusedBySQLiteAreNotInDoubt(t *testing.T) {
	ctx := context.Background()
	open := func(dsn string) *gorm.DB {
		db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if sqlDB, err := db.DB(); err == nil {
				_ = sqlDB.Close()
			}
		})
		return db
	}
	file := "file:" + filepath.Join(t.TempDir(), "a.db") + "?_pragma=journal_mode(DELETE)&_pragma=busy_timeout(50)"
	db, other := open(file), open(file)
	if err := db.AutoMigrate(&model.Task{}, &model.Message{}, &model.ToolCall{}, &model.TaskStateTransition{}); err != nil {
		t.Fatal(err)
	}
	reader := other.Begin()
	defer reader.Rollback()
	var n int64
	if err := reader.Model(&model.Task{}).Count(&n).Error; err != nil {
		t.Fatal(err)
	}

	r := New(&mockDB{db: db}).(*repository)
	err := r.CreateTasks(ctx, []model.Task{{ID: 100, Status: "notstarted", CreatedAt: t0, UpdatedAt: t0}})
	if err == nil || errors.Is(err, ErrCommit) {
		t.Errorf("a refused commit = %v", err)
	}
	if err := reader.Model(&model.Task{}).Count(&n).Error; err != nil || n != 0 {
		t.Errorf("%d tasks are stored, %v", n, err)
	}
}

func TestReleaseHookDelivery(t *testing.T) {
	ctx := context.Background()
	for name, r := range deliveryRepos(t) {
		t.Run(name, func(t *testing.T) {
			later, now := t0.Add(time.Minute), t0.Add(time.Second)
			for id, status := range map[int64]int16{1: model.HookDeliveryProcessing, 2: model.HookDeliveryRouted, 3: model.HookDeliveryPublished} {
				d := delivery(id, 1, status, later)
				d.Attempts, d.Claims = 1, 3
				if err := r.CreateHookDelivery(ctx, d); err != nil {
					t.Fatal(err)
				}
			}
			want := func(id int64, status, attempts int16, next time.Time) {
				t.Helper()
				d, _ := r.GetHookDelivery(ctx, id)
				if d.Status != status || d.Attempts != attempts || !d.NextAttemptAt.Equal(next) || d.Claims != 3 {
					t.Errorf("delivery %d = %+v", id, d)
				}
			}
			// Claimed again since: left to whoever has it.
			if err := r.ReleaseHookDelivery(ctx, 1, 2, now); err != nil {
				t.Fatal(err)
			}
			want(1, model.HookDeliveryProcessing, 1, later)
			for id := int64(1); id <= 3; id++ {
				if err := r.ReleaseHookDelivery(ctx, id, 3, now); err != nil {
					t.Fatal(err)
				}
			}
			want(1, model.HookDeliveryQueued, 0, now)
			want(2, model.HookDeliveryRouted, 1, now)
			want(3, model.HookDeliveryPublished, 1, later)
		})
	}
}

// The due list names each delivery's hook and leaves out the busy hooks', by
// the queue's index.
func TestListDueHookDeliveriesLeavesOutBusyHooks(t *testing.T) {
	ctx := context.Background()
	for name, r := range deliveryRepos(t) {
		t.Run(name, func(t *testing.T) {
			db := r.db.Conn(ctx)
			for id, hook := range map[int64]int64{1: 10, 2: 20} {
				if err := r.CreateHookRegistration(ctx, model.HookRegistration{ID: id, UserID: 7, HookID: hook, Name: "n"}); err != nil {
					t.Fatal(err)
				}
			}
			// Registration 3 is gone.
			for id, reg := range map[int64]int64{100: 1, 101: 2, 102: 3} {
				if err := r.CreateHookDelivery(ctx, delivery(id, reg, model.HookDeliveryQueued, t0.Add(time.Duration(id-200)*time.Second))); err != nil {
					t.Fatal(err)
				}
			}
			list := func(busy []int64) (got []int64) {
				t.Helper()
				ds, err := r.ListDueHookDeliveries(ctx, t0, busy, 10)
				if err != nil {
					t.Fatal(err)
				}
				for _, d := range ds {
					got = append(got, d.ID, d.HookID)
				}
				return got
			}
			if got := list(nil); !slices.Equal(got, []int64{100, 10, 101, 20, 102, 0}) {
				t.Errorf("due = %v", got)
			}
			if got := list([]int64{10}); !slices.Equal(got, []int64{101, 20, 102, 0}) {
				t.Errorf("due = %v", got)
			}

			var old []model.HookDelivery
			for i := int64(1000); i < 4000; i++ {
				old = append(old, delivery(i, 1, model.HookDeliveryPublished, t0))
			}
			if err := db.CreateInBatches(old, 500).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Exec("ANALYZE").Error; err != nil {
				t.Fatal(err)
			}
			explain := "EXPLAIN "
			if name == "sqlite" {
				explain = "EXPLAIN QUERY PLAN "
			}
			var captured string
			if err := db.Callback().Row().After("gorm:row").Register("test:due", func(tx *gorm.DB) {
				captured = tx.Dialector.Explain(tx.Statement.SQL.String(), tx.Statement.Vars...)
			}); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = db.Callback().Row().Remove("test:due") })
			list([]int64{10})
			rows, err := db.Raw(explain + captured).Rows()
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			cols, _ := rows.Columns()
			var plan []string
			for rows.Next() {
				cells := make([]any, len(cols))
				for i := range cells {
					cells[i] = new(any)
				}
				if err := rows.Scan(cells...); err != nil {
					t.Fatal(err)
				}
				step := *(cells[len(cells)-1].(*any))
				if b, ok := step.([]byte); ok {
					step = string(b)
				}
				plan = append(plan, step.(string))
			}
			if got := strings.Join(plan, "\n"); !strings.Contains(got, "idx_hook_deliveries_status_next_attempt_at") {
				t.Errorf("the due list reads past the queue's index:\n%s\nfor %s", got, captured)
			}
		})
	}
}

func TestListHooksInUse(t *testing.T) {
	ctx := context.Background()
	for name, r := range deliveryRepos(t) {
		t.Run(name, func(t *testing.T) {
			db := r.db.Conn(ctx)
			hook := func(id, user int64, on bool) model.Hook {
				return model.Hook{ID: id, UserID: user, Name: string(rune('a' + id)), Version: "1", BlobKey: "k", SHA256: strings.Repeat("0", 64), Manifest: "{}", Enabled: on}
			}
			hooks := []model.Hook{hook(1, 7, true), hook(2, 0, true), hook(3, 0, false), hook(4, 0, true), hook(5, 0, true)}
			if err := db.Create(&hooks).Error; err != nil {
				t.Fatal(err)
			}
			for id, reg := range []model.HookRegistration{{HookID: 1, Enabled: true}, {HookID: 2, Enabled: true}, {HookID: 2, Enabled: true},
				{HookID: 3, Enabled: true}, {HookID: 4, Enabled: false}} {
				reg.ID, reg.UserID, reg.Name = int64(id+1), 7, "n"
				if err := r.CreateHookRegistration(ctx, reg); err != nil {
					t.Fatal(err)
				}
			}
			ids := func(limit int) (got []int64) {
				t.Helper()
				hs, err := r.ListHooksInUse(ctx, limit)
				if err != nil {
					t.Fatal(err)
				}
				for _, h := range hs {
					got = append(got, h.ID)
				}
				return got
			}
			if got := ids(10); !slices.Equal(got, []int64{2, 1}) {
				t.Errorf("in use = %v", got)
			}
			if got := ids(1); !slices.Equal(got, []int64{2}) {
				t.Errorf("the built-in ones first: %v", got)
			}
		})
	}
}
