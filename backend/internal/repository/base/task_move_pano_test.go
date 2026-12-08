// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"
)

// movePanoFixture is the fork fixture with a third workspace, "other", and a
// not started task 300 of the parent linked from Pano docs: an assigned item
// and a plain link in doc 1, doc 2 linked by a tagged chat with no link in
// its text, and doc 3 another account's that quotes the same link.
func movePanoFixture(t *testing.T) (*gorm.DB, Repository, func(ws, task int64) string) {
	t.Helper()
	db, repo := forkDB(t)
	if err := db.Create(&model.Workspace{ID: wfOther, UserID: wfUser, Name: "other [team]"}).Error; err != nil {
		t.Fatalf("seed workspace: %v", err)
	}
	seedForkTask(t, db, wfParent, 100, "ongoing")
	seedForkTask(t, db, wfParent, 300, "notstarted")
	path := func(ws, task int64) string {
		return "/workspaces/" + monoflake.ID(ws).String() + "/tasks/" + monoflake.ID(task).String()
	}
	stamped := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	markdown := "- [ ] rebalance → [@parent](" + path(wfParent, 300) + ` "notstarted")` + "\n" +
		"- [ ] stays → [@parent](" + path(wfParent, 100) + ` "ongoing")` + "\n" +
		"See [the task](" + path(wfParent, 300) + ") and [its answer](" + path(wfParent, 300) + "#m5)."
	for _, r := range []any{
		&model.PanoDoc{ID: 1, UserID: wfUser, Markdown: markdown, UpdatedAt: stamped, Version: 3},
		&model.PanoDoc{ID: 2, UserID: wfUser, Markdown: "a chat about it", UpdatedAt: stamped, Version: 3},
		&model.PanoDoc{ID: 3, UserID: wfUser + 1, Markdown: markdown, UpdatedAt: stamped, Version: 3},
		&model.PanoDocTask{ID: 11, UserID: wfUser, DocID: 1, TaskID: 300, WorkspaceID: wfParent},
		&model.PanoDocTask{ID: 12, UserID: wfUser, DocID: 1, TaskID: 100, WorkspaceID: wfParent},
		&model.PanoDocTask{ID: 13, UserID: wfUser, DocID: 2, TaskID: 300, WorkspaceID: wfParent},
	} {
		if err := db.Create(r).Error; err != nil {
			t.Fatalf("seed %T: %v", r, err)
		}
	}
	return db, repo, path
}

func moveTask300(repo Repository) error {
	_, err := repo.UpdateTask(context.Background(), model.Task{ID: 300, WorkspaceID: wfOther, UpdatedAt: time.Now()}, "WorkspaceID")
	return err
}

// A moved task's Pano links follow it: the link rows, deleted with the
// workspace they name, and each item and link in a doc's text, whose
// assignee is named for the workspace it went to. Nothing else changes.
func TestUpdateTask_AMovedTasksPanoLinksFollowIt(t *testing.T) {
	db, repo, path := movePanoFixture(t)
	stamped := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)

	if err := moveTask300(repo); err != nil {
		t.Fatalf("move: %v", err)
	}

	var rows []model.PanoDocTask
	db.Order("id").Find(&rows)
	if rows[0].WorkspaceID != wfOther || rows[1].WorkspaceID != wfParent || rows[2].WorkspaceID != wfOther {
		t.Errorf("link rows name workspaces %d, %d, %d; want the moved task's two on %d and the other task's on %d",
			rows[0].WorkspaceID, rows[1].WorkspaceID, rows[2].WorkspaceID, wfOther, wfParent)
	}
	var docs []model.PanoDoc
	db.Order("id").Find(&docs)
	want := "- [ ] rebalance → [@other team](" + path(wfOther, 300) + ` "notstarted")` + "\n" +
		"- [ ] stays → [@parent](" + path(wfParent, 100) + ` "ongoing")` + "\n" +
		"See [the task](" + path(wfOther, 300) + ") and [its answer](" + path(wfOther, 300) + "#m5)."
	if docs[0].Markdown != want {
		t.Errorf("the doc reads\n%s\nwant\n%s", docs[0].Markdown, want)
	}
	if docs[0].Version != 4 || !docs[0].UpdatedAt.Equal(stamped) {
		t.Errorf("the rewritten doc has version %d and updated_at %v, want 4 and %v: a new version, in the same place on the board", docs[0].Version, docs[0].UpdatedAt, stamped)
	}
	if docs[1].Version != 3 {
		t.Errorf("a doc whose text names no link of the task moved to version %d, want 3", docs[1].Version)
	}
	if docs[2].Version != 3 || docs[2].Markdown == want {
		t.Errorf("another account's doc changed: version %d, %q", docs[2].Version, docs[2].Markdown)
	}
}

// A task in no doc moves without touching a doc.
func TestUpdateTask_AMovedTaskInNoDocTouchesNone(t *testing.T) {
	db, repo, _ := movePanoFixture(t)
	if err := db.Where("task_id = ?", 300).Delete(&model.PanoDocTask{}).Error; err != nil {
		t.Fatal(err)
	}
	if err := moveTask300(repo); err != nil {
		t.Fatalf("move: %v", err)
	}
	var doc model.PanoDoc
	db.First(&doc, 1)
	if doc.Version != 3 {
		t.Errorf("a doc not linked to the task moved to version %d, want 3", doc.Version)
	}
}

// Any statement of a move can fail, and the move then rolls back whole: the
// task, its links and the docs stay as they were.
func TestUpdateTask_AFailedMoveLeavesPanoAsItWas(t *testing.T) {
	errStatement := errors.New("statement failed")
	for n := 1; ; n++ {
		db, repo, _ := movePanoFixture(t)
		seen := 0
		failNth := func(tx *gorm.DB) {
			seen++
			if seen == n {
				_ = tx.AddError(errStatement)
			}
		}
		_ = db.Callback().Query().Before("gorm:query").Register("fail", failNth)
		_ = db.Callback().Update().Before("gorm:update").Register("fail", failNth)
		_ = db.Callback().Row().Before("gorm:row").Register("fail", failNth)
		err := moveTask300(repo)
		if seen < n {
			if err != nil {
				t.Fatalf("with no statement failed the move returned %v", err)
			}
			if n < 8 {
				t.Fatalf("the move ran only %d statements; the Pano ones are missing", seen)
			}
			return
		}
		if !errors.Is(err, errStatement) {
			t.Fatalf("failing statement %d, the move returned %v, want %v", n, err, errStatement)
		}
		var doc model.PanoDoc
		db.First(&doc, 1)
		if left := countIn(t, db, &model.Task{}, wfParent); left != 2 || doc.Version != 3 || countIn(t, db, &model.PanoDocTask{}, wfParent) != 3 {
			t.Errorf("statement %d failed, yet the move was kept: %d tasks left, doc version %d", n, left, doc.Version)
		}
	}
}
