// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func forEachWaitingDB(t *testing.T, fn func(t *testing.T, db *gorm.DB, r Repository)) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		if err := db.AutoMigrate(&model.Task{}, &model.Message{}, &model.ToolCall{}, &model.TaskStateTransition{}, &model.TaskLatency{}); err != nil {
			t.Fatal(err)
		}
		fn(t, db, r)
	})
}

func messageIDs(msgs []model.Message) (ids []int64) {
	for _, m := range msgs {
		ids = append(ids, m.ID)
	}
	return ids
}

func TestWaitingMessages(t *testing.T) {
	forEachWaitingDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		for _, task := range []model.Task{
			{ID: 1, WorkspaceID: 5, UserID: 7, Assignee: "agent", Status: "ongoing", Title: "t"},
			{ID: 2, WorkspaceID: 6, UserID: 8, Assignee: "agent", Status: "completed"},
			{ID: 3, WorkspaceID: 5, UserID: 7, Assignee: "agent", Status: "ongoing"},
		} {
			if err := db.Create(&task).Error; err != nil {
				t.Fatal(err)
			}
		}
		for _, m := range []model.Message{
			{ID: 13, TaskID: 1, CreatedAt: dbT0.Add(time.Second), Text: "second", WaitsForAgent: true},
			{ID: 12, TaskID: 1, CreatedAt: dbT0, Text: "first", WaitsForAgent: true},
			{ID: 11, TaskID: 1, CreatedAt: dbT0, Text: "had"},
			{ID: 21, TaskID: 2, CreatedAt: dbT0, WaitsForAgent: true},
			{ID: 31, TaskID: 3, CreatedAt: dbT0},
		} {
			if err := r.CreateMessage(ctx, m); err != nil {
				t.Fatal(err)
			}
		}
		// An older server does not name the column.
		if err := db.Exec("INSERT INTO messages (id, created_at, task_id, user_id, sender, text) VALUES (32, ?, 3, 7, 'human', 'old')", dbT0).Error; err != nil {
			t.Fatal(err)
		}

		tasks, err := r.ListTasksWaitedOn(ctx, []int64{5, 6})
		if err != nil || len(tasks) != 2 {
			t.Fatalf("waited on %+v, %v", tasks, err)
		}
		if got := tasks[0]; got.ID != 1 || got.WorkspaceID != 5 || got.UserID != 7 || got.Assignee != "agent" || got.Status != "ongoing" || tasks[1].ID != 2 {
			t.Fatalf("waited on %+v", tasks)
		}
		// In as many statements as it takes, and of no other workspace.
		many := make([]int64, waitedOnChunk, waitedOnChunk+1)
		for i := range many {
			many[i] = int64(1000 + i)
		}
		if tasks, err := r.ListTasksWaitedOn(ctx, append(many, 6)); err != nil || len(tasks) != 1 || tasks[0].ID != 2 {
			t.Fatalf("one workspace's among many: %+v, %v", tasks, err)
		}
		if tasks, err := r.ListTasksWaitedOn(ctx, nil); err != nil || len(tasks) != 0 {
			t.Fatalf("of no workspace: %+v, %v", tasks, err)
		}
		over, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := r.ListTasksWaitedOn(over, []int64{5}); err == nil {
			t.Fatal("a failed read is not told")
		}
		msgs, err := r.ListWaitingMessages(ctx, 1)
		if err != nil || !slices.Equal(messageIDs(msgs), []int64{12, 13}) {
			t.Fatalf("waiting: %v, %v", messageIDs(msgs), err)
		}

		has := func(want, taskID int64, ids ...int64) {
			t.Helper()
			if n, err := r.AgentHasMessages(ctx, taskID, ids); err != nil || n != want {
				t.Fatalf("task %d %v: %d no longer wait, %v; want %d", taskID, ids, n, err, want)
			}
		}
		has(0, 1)
		has(0, 2, 12) // another task's
		has(1, 1, 11, 12)
		has(0, 1, 11, 12) // told once
		if msgs, _ := r.ListWaitingMessages(ctx, 1); !slices.Equal(messageIDs(msgs), []int64{13}) {
			t.Fatalf("still waiting: %v", messageIDs(msgs))
		}
		for _, want := range []int64{1, 0} {
			if n, err := r.HoldWaitingMessages(ctx, 1); err != nil || n != want {
				t.Fatalf("held %d, %v; want %d", n, err, want)
			}
		}
		if tasks, _ := r.ListTasksWaitedOn(ctx, []int64{5, 6}); len(tasks) != 1 || tasks[0].ID != 2 {
			t.Fatalf("still waited on %+v", tasks)
		}
		marked := func(id int64, waits, held bool) {
			t.Helper()
			var m model.Message
			if err := db.Where("id = ?", id).Take(&m).Error; err != nil || m.WaitsForAgent != waits || m.NotDelivered != held {
				t.Fatalf("message %d waits=%v notDelivered=%v, %v; want %v and %v", id, m.WaitsForAgent, m.NotDelivered, err, waits, held)
			}
		}
		marked(13, false, true)
		marked(12, false, false) // the agent had it

		was, err := r.SystemGetTask(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		row := was
		row.Status, row.UpdatedAt = "blocked", dbT0.Add(time.Hour)
		// Given to a person, moved or closed since it was read, the task is
		// left and the message keeps its mark.
		for name, change := range map[string]map[string]any{
			"a person's now": {"assignee": "human"},
			"moved":          {"workspace_id": 6},
			"closed":         {"status": "completed"},
			"another's":      {"user_id": 8},
		} {
			if err := db.Model(&model.Task{}).Where("id = ?", 1).UpdateColumns(change).Error; err != nil {
				t.Fatal(err)
			}
			if _, _, err := r.SendHeldMessage(ctx, row, was, 13, true, "Status"); !errors.Is(err, ErrVersionConflict) {
				t.Fatalf("%s: %v, want a conflict", name, err)
			}
			marked(13, false, true)
			now, err := r.SystemGetTask(ctx, 1)
			if err != nil || now.Status == "blocked" {
				t.Fatalf("%s: the task was written: %+v, %v", name, now, err)
			}
			if err := db.Model(&model.Task{}).Where("id = ?", 1).UpdateColumns(map[string]any{"assignee": was.Assignee,
				"workspace_id": was.WorkspaceID, "status": was.Status, "user_id": was.UserID}).Error; err != nil {
				t.Fatal(err)
			}
		}
		// Nothing is written, the task's columns included, for a message
		// without the mark, or another task's.
		for _, id := range []int64{12, 21} {
			if _, _, err := r.SendHeldMessage(ctx, row, was, id, true, "Status"); !errors.Is(err, ErrNotFound) {
				t.Fatalf("sending %d: %v", id, err)
			}
		}
		if got, err := r.SystemGetTask(ctx, 1); err != nil || got.Status != "ongoing" {
			t.Fatalf("the task was written: %q, %v", got.Status, err)
		}
		got, m, err := r.SendHeldMessage(ctx, row, was, 13, true, "Status")
		if err != nil || got.Status != "blocked" || m.ID != 13 || m.Text != "second" || !m.WaitsForAgent || m.NotDelivered {
			t.Fatalf("sent %+v of %+v, %v", m, got, err)
		}
		marked(13, true, false)

		// The agent has one it was not sent, as when it reads the task.
		if n, err := r.HoldWaitingMessages(ctx, 1); err != nil || n != 1 {
			t.Fatalf("held %d, %v", n, err)
		}
		has(1, 1, 13)
		marked(13, false, false)

		// A database that refuses the write says so, and the task stays.
		now, err := r.SystemGetTask(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Migrator().DropTable(&model.Message{}); err != nil {
			t.Fatal(err)
		}
		if _, _, err := r.SendHeldMessage(ctx, row, now, 13, true, "Status"); err == nil || errors.Is(err, ErrNotFound) || errors.Is(err, ErrVersionConflict) {
			t.Fatalf("sending without the table: %v", err)
		}
	})
}

// The minute check is one read for every account, and stays quick however many
// messages the server holds: with 20,000 of them in the tasks of 1,000 agents
// it reads the few that wait from their own index.
func TestTasksWaitedOnIsOneIndexedRead(t *testing.T) {
	forEachWaitingDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		const agents, each = 1000, 20
		var tasks []model.Task
		var msgs []model.Message
		var workspaces []int64
		for i := int64(1); i <= agents; i++ {
			workspaces = append(workspaces, i)
			tasks = append(tasks, model.Task{ID: i, WorkspaceID: i, UserID: i, Assignee: "agent", Status: "ongoing"})
			for j := int64(0); j < each; j++ {
				msgs = append(msgs, model.Message{ID: i*each + j, TaskID: i, UserID: i, CreatedAt: dbT0, Sender: "human", Text: "hello", WaitsForAgent: i%20 == 0 && j == each-1})
			}
		}
		if err := db.CreateInBatches(tasks, 500).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.CreateInBatches(msgs, 500).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Exec("ANALYZE").Error; err != nil {
			t.Fatal(err)
		}
		var sent []string
		var values []any
		if err := db.Callback().Query().After("gorm:query").Register("test:plan", func(tx *gorm.DB) {
			if !tx.DryRun { // the inner query, as it is built into the outer one
				sent, values = append(sent, tx.Statement.SQL.String()), tx.Statement.Vars
			}
		}); err != nil {
			t.Fatal(err)
		}
		got, err := r.ListTasksWaitedOn(context.Background(), workspaces)
		if err != nil || len(got) != agents/20 {
			t.Fatalf("%d tasks waited on, %v; want %d", len(got), err, agents/20)
		}
		if len(sent) != 1 {
			t.Fatalf("sent %d statements: %v", len(sent), sent)
		}
		const runs = 50
		start := time.Now()
		for range runs {
			if _, err := r.ListTasksWaitedOn(context.Background(), workspaces); err != nil {
				t.Fatal(err)
			}
		}
		t.Logf("one check of %d messages, %d agents: %v", len(msgs), agents, time.Since(start)/runs)

		explain := "EXPLAIN "
		if db.Name() == "sqlite" {
			explain = "EXPLAIN QUERY PLAN "
		}
		rows, err := db.Raw(explain+sent[0], values...).Rows()
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var plan strings.Builder
		cols, _ := rows.Columns()
		for rows.Next() {
			step, into := make([]any, len(cols)), make([]any, len(cols))
			for i := range step {
				into[i] = &step[i]
			}
			if err := rows.Scan(into...); err != nil {
				t.Fatal(err)
			}
			fmt.Fprintln(&plan, step[len(step)-1])
		}
		if !strings.Contains(plan.String(), "idx_messages_waiting") || strings.Contains(plan.String(), "Seq Scan on messages") {
			t.Fatalf("the check does not read the index:\n%s", plan.String())
		}
	})
}
