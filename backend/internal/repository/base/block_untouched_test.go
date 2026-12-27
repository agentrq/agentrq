// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// A task is blocked only while it is still the agent's to leave: ongoing,
// assigned to it, in the workspace that asks, not archived, and with nothing
// written by the person since.
func TestBlockUntouchedTask(t *testing.T) {
	ctx := context.Background()
	since := time.Now()
	for name, r := range editRepos(t) {
		t.Run(name, func(t *testing.T) {
			db := r.conn(ctx)
			tables := []any{&model.Workspace{}, &model.TaskStateTransition{}, &model.TaskLatency{}}
			if err := db.Migrator().DropTable(tables...); err != nil {
				t.Fatal(err)
			}
			if err := db.AutoMigrate(tables...); err != nil {
				t.Fatal(err)
			}
			if err := db.Where("1 = 1").Delete(&model.Message{}).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Where("id >= ?", 100).Delete(&model.Task{}).Error; err != nil {
				t.Fatal(err)
			}
			archived := since
			for _, w := range []model.Workspace{{ID: 1, UserID: 9}, {ID: 2, UserID: 9, ArchivedAt: &archived}} {
				if err := db.Create(&w).Error; err != nil {
					t.Fatal(err)
				}
			}
			id, msg := int64(100), int64(0)
			task := func(change func(*model.Task)) int64 {
				id++
				k := model.Task{ID: id, WorkspaceID: 1, UserID: 9, Status: "ongoing", Assignee: "agent"}
				if change != nil {
					change(&k)
				}
				if err := db.Create(&k).Error; err != nil {
					t.Fatal(err)
				}
				return id
			}
			wrote := func(taskID int64, sender string, at time.Time) int64 {
				msg++
				if err := db.Create(&model.Message{ID: msg, TaskID: taskID, Sender: sender, CreatedAt: at}).Error; err != nil {
					t.Fatal(err)
				}
				return msg
			}
			status := func(id int64) string {
				var k model.Task
				if err := db.Select("status").Where("id = ?", id).Take(&k).Error; err != nil {
					t.Fatal(err)
				}
				return k.Status
			}

			for what, c := range map[string]struct {
				task      int64
				workspace int64
				want      string
			}{
				"the person's now":      {task(func(k *model.Task) { k.Assignee = "human" }), 1, "ongoing"},
				"already completed":     {task(func(k *model.Task) { k.Status = "completed" }), 1, "completed"},
				"moved elsewhere":       {task(func(k *model.Task) { k.WorkspaceID = 3 }), 1, "ongoing"},
				"another account's":     {task(func(k *model.Task) { k.UserID = 8 }), 1, "ongoing"},
				"in an archived place":  {task(func(k *model.Task) { k.WorkspaceID = 2 }), 2, "ongoing"},
				"one that is not there": {999, 1, ""},
			} {
				got, blocked, err := r.BlockUntouchedTask(ctx, c.workspace, c.task, 9, since, nil)
				if err != nil || blocked || got.ID != 0 {
					t.Errorf("%s: blocked %v, %v", what, blocked, err)
				}
				if c.want != "" && status(c.task) != c.want {
					t.Errorf("%s: status %q", what, status(c.task))
				}
			}

			// Written since, in another time zone than since was taken in.
			written := task(nil)
			wrote(written, "human", since.Add(time.Second).In(time.FixedZone("west", -7*3600)))
			if _, blocked, err := r.BlockUntouchedTask(ctx, 1, written, 9, since, nil); err != nil || blocked {
				t.Errorf("written since: blocked %v, %v", blocked, err)
			}

			// What the person wrote before, what the agent wrote since, and a
			// message answered without the agent leave nothing to do.
			free := task(nil)
			wrote(free, "human", since.Add(-time.Second).In(time.FixedZone("east", 7*3600)))
			wrote(free, "agent", since.Add(time.Second))
			local := wrote(free, "human", since.Add(2*time.Second))
			got, blocked, err := r.BlockUntouchedTask(ctx, 1, free, 9, since, []int64{local})
			if err != nil || !blocked || !got.StatusChanged || got.Status != "blocked" {
				t.Errorf("blocked %v, %+v, %v", blocked, got, err)
			}
			if status(free) != "blocked" {
				t.Errorf("status %q", status(free))
			}

			if err := db.Migrator().DropTable(&model.Message{}); err != nil {
				t.Fatal(err)
			}
			if _, blocked, err := r.BlockUntouchedTask(ctx, 1, task(nil), 9, since, nil); err == nil || blocked {
				t.Errorf("with messages unread: blocked %v, %v", blocked, err)
			}
			if err := db.Migrator().DropTable(&model.Workspace{}); err != nil {
				t.Fatal(err)
			}
			if _, blocked, err := r.BlockUntouchedTask(ctx, 1, task(nil), 9, since, nil); err == nil || blocked {
				t.Errorf("with the workspace unread: blocked %v, %v", blocked, err)
			}
		})
	}
}
