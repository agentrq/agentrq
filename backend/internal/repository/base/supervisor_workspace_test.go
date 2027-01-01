// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// A supervisor is the workspace named so and its forks, whatever they are
// named; a fork of another workspace is not one for being named so.
func TestIsSupervisorWorkspace(t *testing.T) {
	db, repo := forkDB(t)
	const sup, supFork, named, stray = int64(31), int64(32), int64(33), int64(34)
	now := time.Now()
	if err := db.Create(&[]model.Workspace{
		{ID: sup, CreatedAt: now, UserID: wfUser, Name: "supervisor"},
		{ID: supFork, CreatedAt: now, UserID: wfUser, Name: "night shift", ForkOfID: sup},
		{ID: named, CreatedAt: now, UserID: wfUser, Name: "supervisor", ForkOfID: wfParent},
		{ID: stray, CreatedAt: now, UserID: wfUser + 1, Name: "supervisor-fork", ForkOfID: sup},
	}).Error; err != nil {
		t.Fatal(err)
	}
	is := func(id, user int64) bool {
		t.Helper()
		ok, err := repo.IsSupervisorWorkspace(context.Background(), id, user)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	for name, tc := range map[string]struct {
		id, user int64
		want     bool
	}{
		"the supervisor":                         {sup, wfUser, true},
		"its fork":                               {supFork, wfUser, true},
		"another workspace":                      {wfParent, wfUser, false},
		"its fork, named supervisor":             {named, wfUser, false},
		"another account's supervisor":           {sup, wfUser + 1, false},
		"a fork of another account's supervisor": {stray, wfUser + 1, false},
		"no workspace":                           {99, wfUser, false},
	} {
		if got := is(tc.id, tc.user); got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}

	// It is what the workspace is now: renamed, neither is one.
	if err := db.Model(&model.Workspace{}).Where("id = ?", sup).UpdateColumn("name", "ops").Error; err != nil {
		t.Fatal(err)
	}
	if is(sup, wfUser) || is(supFork, wfUser) {
		t.Error("a renamed supervisor or its fork still is one")
	}

	if err := db.Migrator().DropTable(&model.Workspace{}, &model.MergedWorkspace{}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.IsSupervisorWorkspace(context.Background(), sup, wfUser); err == nil {
		t.Error("with no workspaces table: want an error")
	}
}

// Merged or given another id, a workspace's old id is no supervisor's at once.
func TestIsSupervisorWorkspace_EndsWithTheID(t *testing.T) {
	db, repo := forkDB(t)
	ctx := context.Background()
	if err := db.Model(&model.Workspace{}).Where("id = ?", wfParent).UpdateColumn("name", "supervisor").Error; err != nil {
		t.Fatal(err)
	}
	want := func(when string, id int64, want bool) {
		t.Helper()
		if ok, err := repo.IsSupervisorWorkspace(ctx, id, wfUser); err != nil || ok != want {
			t.Errorf("%s: %v, %v; want %v", when, ok, err, want)
		}
	}
	want("the fork", wfFork, true)
	if _, err := repo.MergeForkIntoParent(ctx, wfFork, wfParent); err != nil {
		t.Fatal(err)
	}
	want("the merged fork", wfFork, false)
	want("its parent", wfParent, true)
	if _, err := repo.DeleteWorkspace(ctx, wfParent, wfUser); err != nil {
		t.Fatal(err)
	}
	want("deleted", wfParent, false)
}

// A supervisor's fork delegates tasks and writes in other workspaces; merged,
// they are its parent's to follow up, and nobody else's change.
func TestMergeForkIntoParent_GivesTheParentWhatTheForkDidElsewhere(t *testing.T) {
	db, repo := forkDB(t)
	now := time.Now()
	if err := db.Create(&model.Workspace{ID: wfOther, CreatedAt: now, UserID: wfUser, Name: "api"}).Error; err != nil {
		t.Fatal(err)
	}
	for id, by := range map[int64]int64{501: wfFork, 502: wfParent, 503: wfOther, 504: 0} {
		if err := db.Create(&model.Task{ID: id, CreatedAt: now, UpdatedAt: now, WorkspaceID: wfOther, UserID: wfUser, Status: "ongoing", CreatedByWorkspaceID: by}).Error; err != nil {
			t.Fatal(err)
		}
	}
	since := now.Add(-time.Minute)
	for _, r := range []any{
		&model.Message{ID: 601, CreatedAt: now, TaskID: 501, UserID: wfUser, Sender: "human", Text: "by the fork", ByWorkspaceID: wfFork},
		&model.Message{ID: 602, CreatedAt: now, TaskID: 503, UserID: wfUser, Sender: "human", Text: "by another", ByWorkspaceID: wfOther},
		&model.TaskStateTransition{UserID: wfUser, WorkspaceID: wfOther, TaskID: 502, ToState: model.TaskStateFromStatus("ongoing"), CreatedAt: now, ByWorkspaceID: wfFork},
	} {
		if err := db.Create(r).Error; err != nil {
			t.Fatal(err)
		}
	}
	if _, err := repo.MergeForkIntoParent(context.Background(), wfFork, wfParent); err != nil {
		t.Fatal(err)
	}
	// What the parent asks for as the others' changes has none of its fork's.
	counts, err := repo.CountNewMessages(context.Background(), []int64{501, 502, 503}, since, wfParent)
	if err != nil || len(counts) != 1 || counts[503] != 1 {
		t.Errorf("the others' new messages: %v, %v; want one, on 503", counts, err)
	}
	moves, _, err := repo.ListStatusChanges(context.Background(), []int64{502}, since, wfParent)
	if err != nil || len(moves) != 0 {
		t.Errorf("the others' moves: %v, %v; want none", moves, err)
	}
	for id, want := range map[int64]int64{501: wfParent, 502: wfParent, 503: wfOther, 504: 0} {
		var got model.Task
		if err := db.First(&got, id).Error; err != nil {
			t.Fatal(err)
		}
		if got.CreatedByWorkspaceID != want || got.WorkspaceID != wfOther {
			t.Errorf("task %d is by %d in %d, want by %d where it was", id, got.CreatedByWorkspaceID, got.WorkspaceID, want)
		}
	}
}
