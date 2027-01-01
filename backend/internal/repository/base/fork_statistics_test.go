// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/attribution"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/tasklatency"
)

// A task closed in a fork is timed for the parent, and so are the rollups. Its
// history still says it was in the fork, and that the fork's agent closed it.
// The merge then adds nothing: every number is what it was.
func TestTaskClosedInAForkCountsForItsParentOnce(t *testing.T) {
	forEachResetDB(t, func(t *testing.T, db *gorm.DB, repo Repository) {
		for _, table := range []string{"task_latencies", hourlyTaskLatencies, dailyTaskLatencies, monthlyTaskLatencies} {
			if err := db.Exec("DELETE FROM " + table).Error; err != nil {
				t.Fatal(err)
			}
		}
		ctx := attribution.WithWorkspace(context.Background(), rsFork)
		task, err := repo.CreateTask(ctx, model.Task{ID: 9000, WorkspaceID: rsFork, UserID: rsUser, Status: "ongoing"})
		if err != nil {
			t.Fatal(err)
		}
		task.Status = "completed"
		if _, err := repo.UpdateTask(ctx, task, "Status"); err != nil {
			t.Fatal(err)
		}

		var history []model.TaskStateTransition
		if err := db.Where("task_id = ?", task.ID).Order("id").Find(&history).Error; err != nil || len(history) != 2 {
			t.Fatalf("%d transitions, %v, want 2", len(history), err)
		}
		for _, h := range history {
			if h.WorkspaceID != rsFork || h.ByWorkspaceID != rsFork {
				t.Errorf("the change to %s is in %d by %d, want both the fork", h.ToState, h.WorkspaceID, h.ByWorkspaceID)
			}
		}
		l, _ := latencyOf(t, db, task.ID)
		if l.WorkspaceID != rsOld {
			t.Fatalf("the latency is %d's, want the parent's", l.WorkspaceID)
		}

		hour := tasklatency.Floor(l.ClosedAt, tasklatency.Hour)
		if err := repo.AggregateHourlyTaskLatency(ctx, hour, hour+3600); err != nil {
			t.Fatal(err)
		}
		wantOne := func(when string) {
			t.Helper()
			rows, err := repo.ListTaskLatencyRollups(ctx, tasklatency.Hour, rsOld, rsUser, hour, hour+3600)
			if err != nil || len(rows) != len(model.LatencyMetrics) {
				t.Fatalf("%s, the parent has rollups %+v, %v, want one a metric", when, rows, err)
			}
			for _, r := range rows {
				if r.Count != 1 {
					t.Errorf("%s, the parent's metric %d counts %d tasks, want 1", when, r.Metric, r.Count)
				}
			}
			for _, m := range []any{&model.TaskLatency{}, &model.HourlyTaskLatency{}} {
				if n := countIn(t, db, m, rsFork); n != 0 {
					t.Errorf("%s, %d rows of %T are the fork's, want none", when, n, m)
				}
			}
		}
		wantOne("before the merge")
		if _, err := repo.MergeForkIntoParent(ctx, rsFork, rsOld); err != nil {
			t.Fatal(err)
		}
		wantOne("after it")
	})
}

// A closed task moved into a fork is counted for the fork's parent.
func TestTaskMovedToAForkCountsForItsParent(t *testing.T) {
	db, repo := forkDB(t)
	if err := db.Create(&model.Workspace{ID: wfOther, UserID: wfUser, Name: "other"}).Error; err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	task, err := repo.CreateTask(ctx, model.Task{ID: 9000, WorkspaceID: wfOther, UserID: wfUser, Status: "completed"})
	if err != nil {
		t.Fatal(err)
	}
	if l, _ := latencyOf(t, db, task.ID); l.WorkspaceID != wfOther {
		t.Fatalf("the latency is %d's before the move, want its own workspace's", l.WorkspaceID)
	}
	task.WorkspaceID = wfFork
	if _, err := repo.UpdateTask(ctx, task, "WorkspaceID"); err != nil {
		t.Fatal(err)
	}
	if l, _ := latencyOf(t, db, task.ID); l.WorkspaceID != wfParent {
		t.Errorf("the latency is %d's, want the fork's parent's", l.WorkspaceID)
	}
}

// beside answers a callback that runs other beside the first statement at
// says yes to, and gives it a moment before that statement's transaction goes
// on: held back by a lock, other ends after it. wait waits for that end.
func beside(at func(tx *gorm.DB) bool, other func()) (callback func(*gorm.DB), wait func(t *testing.T)) {
	var started atomic.Bool
	done := make(chan struct{})
	callback = func(tx *gorm.DB) {
		if !at(tx) || !started.CompareAndSwap(false, true) {
			return
		}
		go func() {
			defer close(done)
			other()
		}()
		select {
		case <-done:
		case <-time.After(300 * time.Millisecond):
		}
	}
	return callback, func(t *testing.T) {
		t.Helper()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("the other one never ran, or never ended")
		}
	}
}

// What a fork counted on its own is added to its parent's once, though two
// servers starting together both move it, and a later start finds nothing.
func TestMoveForkStatistics(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, repo Repository) {
		migrateAll(t, db)
		for _, w := range []model.Workspace{
			{ID: wfParent, UserID: wfUser, Name: "parent"},
			{ID: wfFork, UserID: wfUser, Name: "fork", ForkOfID: wfParent},
			{ID: wfOther, UserID: wfUser, Name: "other"},
		} {
			if err := db.Create(&w).Error; err != nil {
				t.Fatal(err)
			}
		}
		seedForkStats(t, db, wfParent, 2, 30, statsHour)
		seedForkStats(t, db, wfFork, 3, 600, statsHour, statsLater)
		seedForkStats(t, db, wfOther, 7, 60, statsHour)
		// Its events are the parent's already, so that the second server is not
		// held back by the first one's change to those.
		if err := db.Model(&model.Telemetry{}).Where("workspace_id = ?", wfFork).Update("workspace_id", wfParent).Error; err != nil {
			t.Fatal(err)
		}

		move := func() {
			if _, err := repo.MoveForkStatistics(context.Background()); err != nil {
				t.Errorf("move: %v", err)
			}
		}
		callback, wait := beside(func(tx *gorm.DB) bool {
			return strings.HasPrefix(tx.Statement.SQL.String(), "INSERT INTO hourly_telemetries")
		}, move)
		if err := db.Callback().Raw().After("gorm:raw").Register("beside", callback); err != nil {
			t.Fatal(err)
		}
		move()
		wait(t)
		wantForkStatsWithParent(t, db)
		if n, err := repo.MoveForkStatistics(context.Background()); n != 0 || err != nil {
			t.Errorf("a later start moved %d forks, %v, want none left", n, err)
		}
	})
}

// A fork merged while a sibling's statistics are moved loses none of its own,
// nor of the sibling's: the parent's latency row is read, then written whole.
func TestMoveForkStatistics_WhileASiblingMerges(t *testing.T) {
	const sibling = wfOther + 1
	forEachDB(t, func(t *testing.T, db *gorm.DB, repo Repository) {
		migrateAll(t, db)
		for _, w := range []model.Workspace{
			{ID: wfParent, UserID: wfUser, Name: "parent"},
			{ID: wfFork, UserID: wfUser, Name: "fork", ForkOfID: wfParent},
			{ID: sibling, UserID: wfUser, Name: "sibling", ForkOfID: wfParent},
		} {
			if err := db.Create(&w).Error; err != nil {
				t.Fatal(err)
			}
		}
		seedForkStats(t, db, wfParent, 1, 30, statsHour)
		seedForkStats(t, db, wfFork, 2, 60, statsHour)
		// Latencies only: at the other tables the merge would wait for the move.
		var s tasklatency.Stats
		s.Add(90)
		if err := db.Table(hourlyTaskLatencies).Create(&model.TaskLatencyRollup{PeriodStart: statsHour, UserID: wfUser, WorkspaceID: sibling,
			Metric: uint8(model.LatencyMetricWorked), Count: 1, Sum: 90, Min: 90, Max: 90, Histogram: tasklatency.EncodeHist(s.Hist)}).Error; err != nil {
			t.Fatal(err)
		}

		callback, wait := beside(func(tx *gorm.DB) bool {
			return tx.Statement.Table == hourlyTaskLatencies && slices.Contains(tx.Statement.Vars, any(wfParent))
		}, func() {
			if _, err := repo.MergeForkIntoParent(context.Background(), sibling, wfParent); err != nil {
				t.Errorf("merge: %v", err)
			}
		})
		if err := db.Callback().Query().After("gorm:query").Register("beside", callback); err != nil {
			t.Fatal(err)
		}
		if _, err := repo.MoveForkStatistics(context.Background()); err != nil {
			t.Fatal(err)
		}
		wait(t)
		var counts []int64
		if err := db.Table(hourlyTaskLatencies).Pluck("count", &counts).Error; err != nil {
			t.Fatal(err)
		}
		if len(counts) != 1 || counts[0] != 4 {
			t.Errorf("the hour counts %v, want the parent's one row with 1+2+1", counts)
		}
	})
}

// A fork with rows in only one table of statistics is moved too, whichever
// table it is: one added to moveStatistics but not to hasStatistics fails.
func TestMoveForkStatistics_FindsEveryTable(t *testing.T) {
	for _, m := range workspaceIDTables {
		if !strings.HasPrefix(keptWithoutWorkspace[modelName(m)], "statistics") {
			continue
		}
		t.Run(modelName(m), func(t *testing.T) {
			db, repo := forkDB(t)
			if err := db.Model(m).Create(map[string]any{"workspace_id": wfFork, "user_id": wfUser}).Error; err != nil {
				t.Fatal(err)
			}
			if n, err := repo.MoveForkStatistics(context.Background()); n != 1 || err != nil {
				t.Fatalf("moved %d forks, %v, want the one", n, err)
			}
			if n := countIn(t, db, m, wfParent); n != 1 {
				t.Errorf("the parent has %d rows, want the fork's", n)
			}
		})
	}
}

// A fork whose parent is gone, as one merged since it was listed is, is left
// alone, and the others are still moved.
func TestMoveForkStatistics_WithoutItsParent(t *testing.T) {
	db, repo := forkDB(t)
	const orphan = wfParent - 1 // listed first
	if err := db.Create(&model.Workspace{ID: orphan, CreatedAt: time.Now(), UserID: wfUser, Name: "orphan", ForkOfID: wfOther}).Error; err != nil {
		t.Fatal(err)
	}
	seedForkStats(t, db, orphan, 1, 60, statsHour)
	seedForkStats(t, db, wfFork, 1, 60, statsHour)
	if n, err := repo.MoveForkStatistics(context.Background()); n != 1 || err != nil {
		t.Fatalf("moved %d forks, %v, want only the one with a parent", n, err)
	}
	if n := countIn(t, db, &model.Telemetry{}, orphan); n != 1 {
		t.Errorf("the orphan has %d events, want its own", n)
	}
}

// Failing the Nth statement of the move reaches every error return in turn,
// and leaves the fork's numbers as they were for the next start.
func TestMoveForkStatistics_EachStatementCanFail(t *testing.T) {
	for n := 1; n < 100; n++ {
		db, repo := forkDB(t)
		seedForkStats(t, db, wfFork, 1, 60, statsHour)
		seen := 0
		failNth := func(tx *gorm.DB) {
			if seen++; seen == n {
				_ = tx.AddError(errInjected)
			}
		}
		_ = db.Callback().Query().Before("gorm:query").Register("fail", failNth)
		_ = db.Callback().Update().Before("gorm:update").Register("fail", failNth)
		_ = db.Callback().Raw().Before("gorm:raw").Register("fail", failNth)
		_ = db.Callback().Create().Before("gorm:create").Register("fail", failNth)
		_, err := repo.MoveForkStatistics(context.Background())
		if seen < n {
			if err != nil || n < 15 {
				t.Errorf("a move of %d statements returned %v", seen, err)
			}
			return
		}
		if !errors.Is(err, errInjected) {
			t.Errorf("failing statement %d, the move returned %v", n, err)
		}
		for _, m := range []any{&model.Telemetry{}, &model.HourlyTelemetry{}, &model.MonthlyTaskLatency{}} {
			if left := countIn(t, db, m, wfFork); left != 1 {
				t.Errorf("statement %d: the fork has %d rows of %T, want its 1", n, left, m)
			}
		}
	}
	t.Error("the move never ran all of its statements")
}
