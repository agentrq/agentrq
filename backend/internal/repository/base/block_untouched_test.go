// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"encoding/json"
	"strings"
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
			// waits: a message for the agent, as a person's on the web or in
			// Slack is, and a supervisor's comment is not.
			wrote := func(taskID int64, sender string, at time.Time) int64 {
				msg++
				waits := sender == "human" || sender == "slack"
				if err := db.Create(&model.Message{ID: msg, TaskID: taskID, Sender: sender, CreatedAt: at, WaitsForAgent: waits}).Error; err != nil {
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

			inSlack := task(nil)
			wrote(inSlack, "slack", since.Add(time.Second))
			if _, blocked, err := r.BlockUntouchedTask(ctx, 1, inSlack, 9, since, nil); err != nil || blocked {
				t.Errorf("written in Slack since: blocked %v, %v", blocked, err)
			}
			commented := task(nil)
			msg++
			if err := db.Create(&model.Message{ID: msg, TaskID: commented, Sender: "human", CreatedAt: since.Add(time.Second)}).Error; err != nil {
				t.Fatal(err)
			}
			if _, blocked, err := r.BlockUntouchedTask(ctx, 1, commented, 9, since, nil); err != nil || !blocked {
				t.Errorf("a supervisor's comment since: blocked %v, %v", blocked, err)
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
			if err := db.Migrator().DropTable(&model.Workspace{}, &model.MergedWorkspace{}); err != nil {
				t.Fatal(err)
			}
			if _, blocked, err := r.BlockUntouchedTask(ctx, 1, task(nil), 9, since, nil); err == nil || blocked {
				t.Errorf("with the workspace unread: blocked %v, %v", blocked, err)
			}
		})
	}
}

// A message's field is emptied only while its task is still the workspace's and
// the account's, and that workspace is not archived.
func TestEmptyMessageField(t *testing.T) {
	ctx := context.Background()
	for name, r := range editRepos(t) {
		t.Run(name, func(t *testing.T) {
			db := r.conn(ctx)
			if err := db.Migrator().DropTable(&model.Workspace{}, &model.MergedWorkspace{}); err != nil {
				t.Fatal(err)
			}
			if err := db.AutoMigrate(&model.Workspace{}, &model.MergedWorkspace{}); err != nil {
				t.Fatal(err)
			}
			if err := db.Where("1 = 1").Delete(&model.Message{}).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Where("id >= ?", 200).Delete(&model.Task{}).Error; err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			for _, row := range []any{
				&model.Workspace{ID: 1, UserID: 9}, &model.Workspace{ID: 2, UserID: 9, ArchivedAt: &now},
				&model.Task{ID: 200, WorkspaceID: 1, UserID: 9}, &model.Task{ID: 201, WorkspaceID: 2, UserID: 9},
				&model.Message{ID: 1, TaskID: 200, Metadata: []byte(`{"deniedCommand":"rm","deniedBy":"guard"}`)},
				&model.Message{ID: 2, TaskID: 201, Metadata: []byte(`{"deniedCommand":"rm"}`)},
				&model.Message{ID: 3, TaskID: 200, Metadata: []byte(`[`)},
			} {
				if err := db.Create(row).Error; err != nil && name == "sqlite" {
					t.Fatal(err)
				}
			}
			held := func(id int64) string {
				var m model.Message
				if err := db.Select("metadata").Where("id = ?", id).Take(&m).Error; err != nil {
					t.Fatal(err)
				}
				return string(m.Metadata)
			}
			for what, c := range map[string]struct{ workspace, task, user, message int64 }{
				"moved elsewhere":   {3, 200, 9, 1},
				"another account's": {1, 200, 8, 1},
				"archived":          {2, 201, 9, 2},
			} {
				if err := r.EmptyMessageField(ctx, c.workspace, c.task, c.user, c.message, "deniedCommand"); err != nil {
					t.Errorf("%s: %v", what, err)
				}
				if got := held(c.message); !strings.Contains(got, `"rm"`) {
					t.Errorf("%s: %s", what, got)
				}
			}
			if err := r.EmptyMessageField(ctx, 1, 201, 9, 1, "deniedCommand"); err == nil {
				t.Error("another task's message was written")
			}
			if name == "sqlite" { // Postgres refuses such a row
				if err := r.EmptyMessageField(ctx, 1, 200, 9, 3, "deniedCommand"); err == nil {
					t.Error("metadata that is no object was written over")
				}
			}
			if err := r.EmptyMessageField(ctx, 1, 200, 9, 1, "deniedCommand"); err != nil {
				t.Fatal(err)
			}
			var got map[string]string // Postgres spaces what it stores
			if err := json.Unmarshal([]byte(held(1)), &got); err != nil || got["deniedCommand"] != "" || got["deniedBy"] != "guard" {
				t.Errorf("metadata %v, %v", got, err)
			}
		})
	}
}

// A reply that read the task as ongoing still resumes one blocked since.
func TestResumeIfBlocked(t *testing.T) {
	ctx := context.Background()
	for name, r := range editRepos(t) {
		t.Run(name, func(t *testing.T) {
			db := r.conn(ctx)
			tables := []any{&model.TaskStateTransition{}, &model.TaskLatency{}}
			if err := db.Migrator().DropTable(tables...); err != nil {
				t.Fatal(err)
			}
			if err := db.AutoMigrate(tables...); err != nil {
				t.Fatal(err)
			}
			if err := db.Where("1 = 1").Delete(&model.Message{}).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Where("id >= ?", 300).Delete(&model.Task{}).Error; err != nil {
				t.Fatal(err)
			}
			for i, c := range []struct{ stored, assignee, want string }{
				{"blocked", "agent", "ongoing"},
				{"blocked", "human", "blocked"},
				{"notstarted", "agent", "notstarted"},
				{"completed", "agent", "completed"},
			} {
				id := int64(300 + i)
				if err := db.Create(&model.Task{ID: id, Status: c.stored, Assignee: c.assignee}).Error; err != nil {
					t.Fatal(err)
				}
				read := model.Task{ID: id, Status: "ongoing", Assignee: "agent"}
				got, err := r.PostMessage(ctx, model.Message{ID: id, TaskID: id, Sender: "human"}, read, ResumeIfBlocked)
				if err != nil || got.Status != c.want || got.StatusChanged != (c.want != c.stored) {
					t.Errorf("%s, %s: %q changed %v, %v", c.stored, c.assignee, got.Status, got.StatusChanged, err)
				}
			}
		})
	}
}
