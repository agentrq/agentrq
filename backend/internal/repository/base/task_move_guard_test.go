// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
	"gorm.io/datatypes"
)

// The guard sees the row as it stands when the write holds it, not as the
// caller read it: an agent that took the task up in between refuses the move,
// and nothing of it is written.
func TestUpdateTaskIf_TheGuardSeesTheRowTheWriteHolds(t *testing.T) {
	db, repo := forkDB(t)
	seedForkTask(t, db, wfParent, 300, "notstarted")
	read := model.Task{ID: 300, WorkspaceID: wfOther, UpdatedAt: time.Now()}
	// The agent takes it up after the caller's read.
	if err := db.Model(&model.Task{}).Where("id = ?", 300).Update("status", "ongoing").Error; err != nil {
		t.Fatal(err)
	}

	errStarted := errors.New("started")
	var seen model.Task
	_, err := repo.UpdateTaskIf(context.Background(), read, func(prev model.Task) error {
		seen = prev
		if prev.Status != "notstarted" {
			return errStarted
		}
		return nil
	}, "WorkspaceID")

	if !errors.Is(err, errStarted) || seen.Status != "ongoing" {
		t.Fatalf("got %v with the guard seeing %q; want the guard's refusal of the ongoing row", err, seen.Status)
	}
	if countIn(t, db, &model.Task{}, wfParent) != 1 || countIn(t, db, &model.TaskStateTransition{}, wfParent) != 1 {
		t.Errorf("a refused move was written")
	}
}

// A task moved to an unrelated workspace has its files' links point at their
// keys there, where the caller copied them, in the task and in its messages;
// a move between a fork and its parent, which keep files in one place, or a
// link to another task's file, changes nothing. On Postgres too, where
// attachments is jsonb.
func TestUpdateTask_AMovedTasksAttachmentLinksFollowIt(t *testing.T) {
	for _, d := range historyDBs(t) {
		t.Run(d.name, func(t *testing.T) {
			db := d.db
			if err := db.Migrator().DropTable(&model.Workspace{}); err != nil {
				t.Fatal(err)
			}
			if err := db.AutoMigrate(&model.Workspace{}); err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			for _, w := range []model.Workspace{
				{ID: wfParent, CreatedAt: now, UserID: wfUser, Name: "parent"},
				{ID: wfFork, CreatedAt: now, UserID: wfUser, Name: "parent fork", ForkOfID: wfParent},
				{ID: wfOther, CreatedAt: now, UserID: wfUser, Name: "other"},
			} {
				if err := db.Create(&w).Error; err != nil {
					t.Fatal(err)
				}
			}
			repo := New(&mockDB{db: db})
			link := func(ws, task int64, id string) string {
				return "https://files.example/" + storage.AttachmentKey(ws, task, id)
			}
			files := `[{"id": "a1", "url": "` + link(wfParent, 300, "a1") + `"}, {"id": "x", "url": "` + link(wfParent, 100, "x") + `"}]`
			rows := []any{
				&model.Task{ID: 300, CreatedAt: now, UpdatedAt: now, WorkspaceID: wfParent, UserID: wfUser, Status: "notstarted", Attachments: datatypes.JSON(files)},
				&model.Message{ID: 301, CreatedAt: now, TaskID: 300, UserID: wfUser, Sender: "human", Attachments: datatypes.JSON(files)},
			}
			for _, r := range rows {
				if err := db.Create(r).Error; err != nil {
					t.Fatal(err)
				}
			}
			stored := func() (string, string) {
				var task model.Task
				var msg model.Message
				db.First(&task, 300)
				db.First(&msg, 301)
				return string(task.Attachments), string(msg.Attachments)
			}
			move := func(to int64) model.Task {
				t.Helper()
				res, err := repo.UpdateTask(context.Background(), model.Task{ID: 300, WorkspaceID: to, UpdatedAt: time.Now()}, "WorkspaceID")
				if err != nil {
					t.Fatalf("move to %d: %v", to, err)
				}
				return res
			}

			before, _ := stored()
			move(wfFork)
			if task, msg := stored(); task != before || msg != before {
				t.Fatalf("a move into the parent's fork changed the links: %s / %s", task, msg)
			}

			res := move(wfOther)
			task, msg := stored()
			moved, kept := link(wfOther, 300, "a1"), link(wfParent, 100, "x")
			for _, got := range []string{task, msg, string(res.Attachments)} {
				if !strings.Contains(got, moved) || strings.Contains(got, link(wfParent, 300, "a1")) || !strings.Contains(got, kept) {
					t.Errorf("after the move the links read %s; want %s, and %s untouched", got, moved, kept)
				}
			}
		})
	}
}

// A task's attachments are its own and its messages', never another task's.
func TestGetTaskAttachments_ListsOneTasksFiles(t *testing.T) {
	db, repo := forkDB(t)
	seedForkTask(t, db, wfParent, 300, "notstarted")
	seedForkTask(t, db, wfParent, 400, "notstarted")
	for _, r := range []struct {
		m    any
		id   int64
		file string
	}{{&model.Task{}, 300, "t"}, {&model.Message{}, 301, "m"}, {&model.Task{}, 400, "other"}} {
		if err := db.Model(r.m).Where("id = ?", r.id).Update("attachments", datatypes.JSON(`[{"id":"`+r.file+`","mimeType":"text/plain"}]`)).Error; err != nil {
			t.Fatal(err)
		}
	}
	got, err := repo.GetTaskAttachments(context.Background(), 300)
	if err != nil || len(got) != 2 || got[0] != (model.TaskAttachment{TaskID: 300, ID: "t", MimeType: "text/plain"}) || got[1].ID != "m" {
		t.Errorf("got %+v, %v; want the task's file and its message's", got, err)
	}
}
