// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// Only an old fork made for a task, with none in it, is listed: never one a
// person made, empty or not, nor one that had its task and lost it since.
func TestListForksAwaitingTask(t *testing.T) {
	db, repo := forkDB(t)
	ctx, now := context.Background(), time.Now()
	const left, fresh, used, gets = wfOther, wfOther + 1, wfOther + 2, wfOther + 3
	for _, w := range []model.Workspace{
		// Another zone, which SQLite's own comparison of times gets wrong.
		{ID: left, CreatedAt: now.Add(-time.Hour).In(time.FixedZone("", 9*3600)), AwaitsTask: true},
		{ID: fresh, CreatedAt: now, AwaitsTask: true},
		{ID: used, CreatedAt: now.Add(-time.Hour), AwaitsTask: true},
		{ID: gets, CreatedAt: now.Add(-time.Hour), AwaitsTask: true},
	} {
		w.UserID, w.ForkOfID = wfUser, wfParent
		if err := db.Create(&w).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Model(&model.Workspace{}).Where("id = ?", wfFork).UpdateColumn("created_at", now.Add(-time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	seedForkTask(t, db, used, 10, "completed")
	seedForkTask(t, db, wfParent, 20, "ongoing")

	list := func() (ids []int64) {
		t.Helper()
		forks, err := repo.ListForksAwaitingTask(ctx, now.Add(-time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range forks {
			ids = append(ids, w.ID)
		}
		return ids
	}
	if got := list(); !slices.Equal(got, []int64{left, gets}) {
		t.Fatalf("listed %v, want %v", got, []int64{left, gets})
	}

	// The task comes, and goes again: the fork stays, as any other.
	if _, err := repo.UpdateTask(ctx, model.Task{ID: 20, UserID: wfUser, WorkspaceID: gets, UpdatedAt: now}, "WorkspaceID"); err != nil {
		t.Fatal(err)
	}
	if got := list(); !slices.Equal(got, []int64{left}) {
		t.Errorf("listed %v with the task there, want %v", got, []int64{left})
	}
	if _, err := repo.UpdateTask(ctx, model.Task{ID: 20, UserID: wfUser, WorkspaceID: wfParent, UpdatedAt: now}, "WorkspaceID"); err != nil {
		t.Fatal(err)
	}
	if got := list(); !slices.Equal(got, []int64{left}) {
		t.Errorf("listed %v once the task had left, want %v", got, []int64{left})
	}
}

// A move whose mark cannot be taken off does not happen: the fork would be
// taken for an empty one later.
func TestUpdateTask_AMoveTakesTheMarkOff(t *testing.T) {
	db, repo := forkDB(t)
	seedForkTask(t, db, wfParent, 20, "ongoing")
	if err := db.Exec("UPDATE workspaces SET awaits_task = 1 WHERE id = ?", wfFork).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TRIGGER no_mark BEFORE UPDATE OF awaits_task ON workspaces BEGIN SELECT RAISE(ABORT, 'refused'); END").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := repo.UpdateTask(context.Background(), model.Task{ID: 20, UserID: wfUser, WorkspaceID: wfFork, UpdatedAt: time.Now()}, "WorkspaceID"); err == nil {
		t.Fatal("moved")
	}
	var at int64
	if err := db.Model(&model.Task{}).Where("id = 20").Pluck("workspace_id", &at).Error; err != nil || at != wfParent {
		t.Errorf("the task is in %d (%v), want it where it was", at, err)
	}
}
