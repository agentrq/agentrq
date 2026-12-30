// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/card"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

// askedLongAgo before a message's metadata writes it past card.MaxWait ago.
const askedLongAgo = "old "

// pendingCardCases are tasks and their threads, oldest message first, with
// whether each waits for a person on a card.
func pendingCardCases(now time.Time) []struct {
	name   string
	status string
	waits  bool
	msgs   []string
} {
	const approval = `{"type":"permission_request","status":"pending"}`
	question := func(expires time.Time) string {
		return fmt.Sprintf(`{"type":"elicitation_request","status":"pending","expiresAt":%q}`, expires.UTC().Format(time.RFC3339))
	}
	return []struct {
		name   string
		status string
		waits  bool
		msgs   []string
	}{
		{"an approval, the newest message", "ongoing", true, []string{``, approval}},
		{"an approval with a message written after it", "ongoing", true, []string{approval, ``}},
		{"an approval with the agent at work after it", "blocked", true, []string{approval, `{"type":"agent_usage"}`, ``}},
		{"a question with a message written after it", "ongoing", true, []string{question(now.Add(time.Hour)), ``}},
		{"a question from before deadlines were kept", "ongoing", true, []string{`{"type":"elicitation_request","status":"pending"}`}},
		{"a question past its deadline", "ongoing", false, []string{question(now.Add(-time.Minute))}},
		{"a question whose deadline is no time", "ongoing", true, []string{`{"type":"elicitation_request","status":"pending","expiresAt":"soon"}`}},
		{"an old question whose deadline is no time", "ongoing", false, []string{askedLongAgo + `{"type":"elicitation_request","status":"pending","expiresAt":"soon"}`}},
		{"an old question whose deadline is in another shape", "ongoing", false, []string{askedLongAgo + `{"type":"elicitation_request","status":"pending","expiresAt":"2099-01-01T00:00:00+01:00"}`}},
		{"an old question from before deadlines were kept", "ongoing", false, []string{askedLongAgo + `{"type":"elicitation_request","status":"pending"}`}},
		{"an answered approval", "ongoing", false, []string{`{"type":"permission_request","status":"allow"}`, ``}},
		{"an answered question", "ongoing", false, []string{`{"type":"elicitation_request","status":"accept"}`}},
		{"a plan with an item still pending", "ongoing", false, []string{`{"type":"agent_plan","entries":[{"status":"pending"}]}`}},
		{"something pending that is no card", "ongoing", false, []string{`{"status":"pending"}`}},
		{"an approval left on a completed task", "completed", false, []string{approval, ``}},
		{"a question left on a rejected task", "rejected", false, []string{question(now.Add(time.Hour))}},
		{"no card", "ongoing", false, []string{``}},
	}
}

// seedPendingCards creates one task per case, IDs 1 up, and a waiting task of
// another user, which nothing of this user's may show. It returns the ids of
// the tasks that wait, in order.
func seedPendingCards(t *testing.T, repo *repository) []int64 {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	cases := pendingCardCases(now)
	msgID := int64(1000)
	seed := func(taskID, userID int64, status string, msgs []string) {
		at := now.Add(time.Duration(taskID) * time.Second)
		if _, err := repo.CreateTask(ctx, model.Task{ID: taskID, CreatedAt: at, UpdatedAt: at, WorkspaceID: arWorkspaceID, UserID: userID, Status: status}); err != nil {
			t.Fatalf("create task: %v", err)
		}
		for _, metadata := range msgs {
			msgID++
			m := model.Message{ID: msgID, CreatedAt: now.Add(time.Duration(msgID-2000) * time.Second), TaskID: taskID, UserID: userID, Sender: "agent", Text: "text"}
			if old, ok := strings.CutPrefix(metadata, askedLongAgo); ok {
				metadata, m.CreatedAt = old, now.Add(-card.MaxWait-time.Minute)
			}
			if metadata != "" {
				m.Metadata = datatypes.JSON(metadata)
			}
			if err := repo.CreateMessage(ctx, m); err != nil {
				t.Fatalf("create message: %v", err)
			}
		}
	}
	var waiting []int64
	for i, c := range cases {
		seed(int64(i+1), arUserID, c.status, c.msgs)
		if c.waits {
			waiting = append(waiting, int64(i+1))
		}
	}
	seed(500, arOtherUserID, "ongoing", cases[0].msgs)
	return waiting
}

func sortedTaskIDs(tasks []model.Task) []int64 {
	var ids []int64
	for _, t := range tasks {
		ids = append(ids, t.ID)
	}
	slices.Sort(ids)
	return ids
}

func TestPendingCards(t *testing.T) {
	ctx := context.Background()
	for _, d := range historyDBs(t) {
		t.Run(d.name, func(t *testing.T) {
			repo := New(&mockDB{db: d.db}).(*repository)
			want := seedPendingCards(t, repo)

			t.Run("pending on me", func(t *testing.T) {
				tasks, err := repo.ListTasks(ctx, TaskFilter{Filter: "pending_approval"}, arUserID)
				if err != nil {
					t.Fatal(err)
				}
				if got := sortedTaskIDs(tasks); !slices.Equal(got, want) {
					t.Errorf("listed %v, want %v", got, want)
				}
				team, err := repo.ListTasksInWorkspaces(ctx, TaskFilter{Filter: "pending_approval"}, []int64{arWorkspaceID})
				if err != nil {
					t.Fatal(err)
				}
				if got := sortedTaskIDs(team); !slices.Equal(got, append(slices.Clone(want), 500)) {
					t.Errorf("listed by workspace %v, want %v and 500", got, want)
				}
			})

			t.Run("the counts", func(t *testing.T) {
				all, err := repo.GetTaskCountsByWorkspace(ctx, arUserID)
				if err != nil {
					t.Fatal(err)
				}
				one, err := repo.GetWorkspaceTaskCountsByCategory(ctx, arWorkspaceID, arUserID)
				if err != nil {
					t.Fatal(err)
				}
				if got := all[arWorkspaceID]["pending"]; got != int64(len(want)) {
					t.Errorf("all workspaces count %d, want %d", got, len(want))
				}
				if got := one["pending"]; got != int64(len(want)) {
					t.Errorf("one workspace counts %d, want %d", got, len(want))
				}
			})

			t.Run("awaiting a reply", func(t *testing.T) {
				tasks, err := repo.ListTasks(ctx, TaskFilter{AwaitingReply: true}, arUserID)
				if err != nil {
					t.Fatal(err)
				}
				if got := sortedTaskIDs(tasks); !slices.Equal(got, want) {
					t.Errorf("listed %v, want %v", got, want)
				}
			})

			t.Run("the cards a list carries", func(t *testing.T) {
				tasks, err := repo.ListTasks(ctx, TaskFilter{Filter: "pending_approval", PreloadMessages: true}, arUserID)
				if err != nil {
					t.Fatal(err)
				}
				for _, task := range tasks {
					if !slices.ContainsFunc(task.Messages, func(m model.Message) bool {
						return len(m.Metadata) > 0 && string(m.Metadata) != `{"type":"agent_usage"}`
					}) {
						t.Errorf("task %d is listed without its card: %d messages", task.ID, len(task.Messages))
					}
				}
			})
		})
	}
}

// A question with no deadline is judged by when it was asked, an instant:
// SQLite holds it as text with its writer's offset, whatever zone reads it.
func TestPendingCardsAreJudgedAsInstants(t *testing.T) {
	ctx := context.Background()
	zones := []*time.Location{time.UTC, time.FixedZone("east", 9*3600), time.FixedZone("west", -5*3600)}
	for _, d := range historyDBs(t) {
		t.Run(d.name, func(t *testing.T) {
			repo := New(&mockDB{db: d.db}).(*repository)
			now := time.Now().Truncate(time.Second)
			var waiting []int64
			id := int64(0)
			for _, zone := range zones {
				for _, age := range []time.Duration{card.MaxWait / 2, card.MaxWait + 40*time.Minute} {
					id++
					if _, err := repo.CreateTask(ctx, model.Task{ID: id, CreatedAt: now, UpdatedAt: now, WorkspaceID: arWorkspaceID, UserID: arUserID, Status: "ongoing"}); err != nil {
						t.Fatal(err)
					}
					m := model.Message{ID: 100 + id, CreatedAt: now.Add(-age).In(zone), TaskID: id, UserID: arUserID, Sender: "agent",
						Metadata: datatypes.JSON(`{"type":"elicitation_request","status":"pending"}`)}
					if err := repo.CreateMessage(ctx, m); err != nil {
						t.Fatal(err)
					}
					if age < card.MaxWait {
						waiting = append(waiting, id)
					}
				}
			}
			for _, zone := range zones {
				tasks, err := repo.ListTasks(ctx, TaskFilter{Filter: "pending_approval", AsOf: now.In(zone)}, arUserID)
				if err != nil {
					t.Fatal(err)
				}
				if got := sortedTaskIDs(tasks); !slices.Equal(got, waiting) {
					t.Errorf("read in %s: listed %v, want %v", zone, got, waiting)
				}
			}
		})
	}
}

// A list carries the card that put a task on it, even when the question's
// deadline passes while the list is read.
func TestAListKeepsTheCardItChoseATaskBy(t *testing.T) {
	ctx := context.Background()
	for _, d := range historyDBs(t) {
		t.Run(d.name, func(t *testing.T) {
			repo := New(&mockDB{db: d.db}).(*repository)
			now := time.Now()
			if _, err := repo.CreateTask(ctx, model.Task{ID: 1, CreatedAt: now, UpdatedAt: now, WorkspaceID: arWorkspaceID, UserID: arUserID, Status: "ongoing"}); err != nil {
				t.Fatal(err)
			}
			deadline := now.Add(2 * time.Second).UTC().Truncate(time.Second)
			for i, metadata := range []string{fmt.Sprintf(`{"type":"elicitation_request","status":"pending","expiresAt":%q}`, deadline.Format(card.DeadlineLayout)), `{}`} {
				if err := repo.CreateMessage(ctx, model.Message{ID: int64(10 + i), CreatedAt: now, TaskID: 1, UserID: arUserID, Sender: "agent", Metadata: datatypes.JSON(metadata)}); err != nil {
					t.Fatal(err)
				}
			}
			if err := d.db.Callback().Query().After("gorm:query").Register("test:slow", func(tx *gorm.DB) {
				if tx.Statement.Table == "tasks" {
					time.Sleep(time.Until(deadline.Add(100 * time.Millisecond)))
				}
			}); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = d.db.Callback().Query().Remove("test:slow") })
			tasks, err := repo.ListTasks(ctx, TaskFilter{Filter: "pending_approval", PreloadMessages: true}, arUserID)
			if err != nil || len(tasks) != 1 || len(tasks[0].Messages) != 2 {
				t.Fatalf("tasks = %v, %v; want the task with its card and its newest message", tasks, err)
			}
		})
	}
}

// Every list and count of what waits is asked for the pending messages, a
// handful of all messages: they must be reached by their index, not by reading
// every thread. A second start makes no index again.
func TestPendingCardsUseTheirIndex(t *testing.T) {
	ctx := context.Background()
	for _, d := range historyDBs(t) {
		t.Run(d.name, func(t *testing.T) {
			repo := New(&mockDB{db: d.db}).(*repository)
			for i := range 2 {
				if err := MakePendingIndex(d.db); err != nil {
					t.Fatalf("make the index, start %d: %v", i+1, err)
				}
			}
			now := time.Now()
			var tasks []model.Task
			var msgs []model.Message
			for i := int64(1); i <= 200; i++ {
				tasks = append(tasks, model.Task{ID: i, CreatedAt: now, UpdatedAt: now, WorkspaceID: arWorkspaceID, UserID: arUserID, Status: "ongoing"})
				for j := int64(1); j <= 20; j++ {
					m := model.Message{ID: i*100 + j, CreatedAt: now, TaskID: i, UserID: arUserID, Sender: "agent"}
					if i%50 == 0 && j == 1 {
						m.Metadata = datatypes.JSON(`{"type":"permission_request","status":"pending"}`)
					}
					msgs = append(msgs, m)
				}
			}
			for _, err := range []error{d.db.CreateInBatches(tasks, 100).Error, d.db.CreateInBatches(msgs, 500).Error, d.db.Exec("ANALYZE").Error} {
				if err != nil {
					t.Fatal(err)
				}
			}

			var sent []string
			if err := d.db.Callback().Row().After("gorm:row").Register("test:plan", func(tx *gorm.DB) {
				sent = append(sent, tx.Dialector.Explain(tx.Statement.SQL.String(), tx.Statement.Vars...))
			}); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = d.db.Callback().Row().Remove("test:plan") })
			counts, err := repo.GetTaskCountsByWorkspace(ctx, arUserID)
			if err != nil || counts[arWorkspaceID]["pending"] != 4 {
				t.Fatalf("counts = %v, %v; want 4 pending", counts, err)
			}

			explain := "EXPLAIN "
			if d.name == "sqlite" {
				explain = "EXPLAIN QUERY PLAN "
			}
			rows, err := d.db.Raw(explain + sent[len(sent)-1]).Rows()
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			cols, err := rows.Columns()
			if err != nil {
				t.Fatal(err)
			}
			var plan strings.Builder
			for rows.Next() {
				cells := make([]any, len(cols))
				for i := range cells {
					cells[i] = new(any)
				}
				if err := rows.Scan(cells...); err != nil {
					t.Fatal(err)
				}
				// The step is the last column: SQLite's detail, Postgres's line.
				fmt.Fprintln(&plan, *cells[len(cells)-1].(*any))
			}
			if !strings.Contains(plan.String(), pendingIndex) {
				t.Errorf("the count of what waits does not use %s:\n%s", pendingIndex, plan.String())
			}
		})
	}
}
