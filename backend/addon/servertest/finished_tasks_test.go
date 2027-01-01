// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// An add-on counts an account's old finished tasks, then deletes them a few
// at a time: with their files, those of an archived workspace too, and
// nobody else's. The add-ons hear of each as the server's own doing.
func TestFinishedTasksOfAnAddOn(t *testing.T) {
	for _, onPostgres := range []bool{false, true} {
		t.Run(fmt.Sprintf("postgres=%v", onPostgres), func(t *testing.T) {
			dir := t.TempDir()
			s := start(t, Options{Postgres: onPostgres, Config: map[string]string{"storage": "dir: " + dir}})
			// The files stored for a task, wherever they are kept.
			files := func(task int64) int {
				names, err := filepath.Glob(filepath.Join(dir, "artifacts", "w-*", b62(task), "*"))
				s.must(err)
				return len(names)
			}
			const closed = int64(1002)
			s.AddWorkspace(closed, alice, "closed")
			h, ctx := s.Host("probe"), t.Context()
			old, before := time.Now().Add(-100*24*time.Hour), time.Now().Add(-90*24*time.Hour)
			made := func(user, workspace int64, status string, at time.Time) int64 {
				task, err := h.CreateTask(ctx, addon.NewTask{UserID: user, WorkspaceID: workspace, Title: status, Assignee: "human",
					Attachments: []addon.File{{Filename: "a.txt", MimeType: "text/plain", Data: []byte("hi")}}}, nil)
				if err != nil {
					t.Fatal(err)
				}
				s.must(s.DB().Model(&model.Task{ID: task.ID}).UpdateColumns(map[string]any{"status": status, "updated_at": at}).Error)
				if n := files(task.ID); n != 1 {
					t.Fatalf("the task made stored %d files", n)
				}
				return task.ID
			}
			var goes, stays []int64
			for _, m := range []struct {
				user, workspace int64
				status          string
				at              time.Time
				goes            bool
			}{
				{alice, api, "completed", old, true}, {alice, api, "rejected", old, true}, {alice, closed, "completed", old, true},
				{alice, api, "completed", time.Now(), false}, {alice, api, "notstarted", old, false}, {bob, web, "completed", old, false},
			} {
				if id := made(m.user, m.workspace, m.status, m.at); m.goes {
					goes = append(goes, id)
				} else {
					stays = append(stays, id)
				}
			}
			// Moved since, its file stays under the workspace its link names.
			moved := made(alice, api, "completed", old)
			s.must(s.DB().Model(&model.Task{ID: moved}).UpdateColumn("workspace_id", closed).Error)
			goes = append(goes, moved)
			s.must(s.DB().Model(&model.Workspace{ID: closed}).UpdateColumn("archived_at", time.Now()).Error)
			events, err := h.Events(ctx)
			s.must(err)

			if n, err := h.CountFinishedTasks(ctx, alice, before); err != nil || n != 4 {
				t.Errorf("counted %d, %v, want 4", n, err)
			}
			if n, _, err := h.DeleteFinishedTasks(ctx, alice, time.Now(), 0, 10); err == nil || n != 0 {
				t.Errorf("today's tasks: deleted %d, %v", n, err)
			}
			after := int64(0)
			for i, want := range []int{2, 2, 0} {
				var n int
				if n, after, err = h.DeleteFinishedTasks(ctx, alice, before, after, 2); err != nil || n != want || (after == 0) != (i == 2) {
					t.Errorf("deleted %d up to %d, %v, want %d", n, after, err, want)
				}
			}
			var left []int64
			s.must(s.DB().Model(&model.Task{}).Order("id").Pluck("id", &left).Error)
			if !slices.Equal(left, stays) {
				t.Errorf("the tasks left are %v, want %v", left, stays)
			}
			for _, id := range goes {
				if n := files(id); n != 0 {
					t.Errorf("task %d left %d files", id, n)
				}
			}
			for _, id := range stays {
				if n := files(id); n != 1 {
					t.Errorf("task %d, which stays, has %d files", id, n)
				}
			}
			heard := map[int64]string{}
			for wait := time.After(5 * time.Second); len(heard) < len(goes); {
				select {
				case e := <-events:
					if e.Type == "task.deleted" {
						heard[e.ResourceID] = e.Actor
					}
				case <-wait:
					t.Fatalf("heard of %v only", heard)
				}
			}
			lines := 0
			for _, l := range s.Log() {
				if l["action"] == "workspace.task.expire" {
					lines++
					if l["actor"] != "system" || l["user_id"] != b62(alice) {
						t.Errorf("the trail says %v", l)
					}
				}
			}
			for _, id := range goes {
				if heard[id] != "system" {
					t.Errorf("task %d was deleted by %q", id, heard[id])
				}
			}
			if lines != len(goes) {
				t.Errorf("%d audit lines, want %d", lines, len(goes))
			}
		})
	}
}
