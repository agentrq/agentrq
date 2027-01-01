// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/attribution"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

const (
	ihUser    = int64(7)
	ihHere    = int64(5)
	ihThere   = int64(6)
	ihClaude  = int64(31)
	ihCodex   = int64(32)
	ihMinutes = 10
)

// inHand lists the tasks as id, then "+" for taken up and "!" for started since.
func inHand(t *testing.T, r Repository, since, asked time.Time) []string {
	t.Helper()
	tasks, err := r.ListTasksInHand(context.Background(), ihHere, ihUser, []int64{ihClaude}, since, asked)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, task := range tasks {
		s := fmt.Sprint(task.ID)
		if task.TakenUp {
			s += "+"
		}
		if task.StartedSince {
			s += "!"
		}
		out = append(out, s)
	}
	slices.Sort(out)
	return out
}

func TestListTasksInHand(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateTaskTables(t, db)
		asked := time.Now()
		since := asked.Add(-ihMinutes * time.Minute)
		old, late := since.Add(-time.Second), since.Add(time.Second)
		seed := func(task model.Task) {
			if task.UserID == 0 {
				task.UserID = ihUser
			}
			if task.Assignee == "" {
				task.Assignee = "agent"
			}
			if err := db.Create(&task).Error; err != nil {
				t.Fatal(err)
			}
		}
		started := func(id, agent, by int64, at time.Time) {
			if err := db.Create(&model.TaskStateTransition{TaskID: id, UserID: ihUser, ToState: model.TaskStateOngoing, AgentID: agent, ByWorkspaceID: by, CreatedAt: at}).Error; err != nil {
				t.Fatal(err)
			}
		}
		wrote := func(id, agent, by int64, sender string) {
			if err := db.Create(&model.Message{ID: 1000 + id, TaskID: id, UserID: ihUser, Sender: sender, AgentID: agent, ByWorkspaceID: by}).Error; err != nil {
				t.Fatal(err)
			}
		}
		// Here: the open and not started ones of any age, the rest only of late.
		for i, status := range []string{"ongoing", "blocked", "notstarted", "completed", "cron"} {
			seed(model.Task{ID: int64(10 + i), WorkspaceID: ihHere, Status: status, UpdatedAt: old})
			seed(model.Task{ID: int64(20 + i), WorkspaceID: ihHere, Status: status, UpdatedAt: late})
		}
		// Elsewhere only of late, and never another account's.
		seed(model.Task{ID: 30, WorkspaceID: ihThere, Status: "ongoing", UpdatedAt: old})
		seed(model.Task{ID: 31, WorkspaceID: ihThere, Status: "ongoing", UpdatedAt: late})
		seed(model.Task{ID: 32, WorkspaceID: ihHere, UserID: ihUser + 1, Status: "ongoing", UpdatedAt: late})

		if got, want := inHand(t, r, since, asked), []string{"10", "11", "12", "20", "21", "22", "23", "24", "31"}; !slices.Equal(got, want) {
			t.Errorf("listed %v, want %v", got, want)
		}
		if err := db.Where("id > 0").Delete(&model.Task{}).Error; err != nil {
			t.Fatal(err)
		}

		// Who worked on it, by its history and the messages.
		seed(model.Task{ID: 40, WorkspaceID: ihHere, Status: "notstarted", AgentID: ihCodex}) // handed on
		started(40, ihClaude, ihHere, old)
		seed(model.Task{ID: 41, WorkspaceID: ihHere, Status: "ongoing", AgentID: ihCodex}) // never its
		started(41, ihCodex, ihHere, old)
		wrote(41, ihClaude, ihHere, "agent")
		seed(model.Task{ID: 42, WorkspaceID: ihHere, Status: "ongoing", AgentID: ihCodex}) // a person started it, it worked on it
		started(42, 0, 0, old)
		wrote(42, ihClaude, ihHere, "agent")
		seed(model.Task{ID: 43, WorkspaceID: ihHere, Status: "ongoing", AgentID: ihCodex}) // a person started it for another
		started(43, 0, 0, old)
		seed(model.Task{ID: 44, WorkspaceID: ihHere, Status: "ongoing", Assignee: "human"}) // a note on the human's own
		started(44, 0, 0, old)
		wrote(44, ihClaude, ihHere, "agent")
		seed(model.Task{ID: 45, WorkspaceID: ihHere, Status: "ongoing", Assignee: "human"}) // by agentrq-ws, which names nobody
		started(45, 0, ihHere, old)
		seed(model.Task{ID: 46, WorkspaceID: ihHere, Status: "ongoing", AgentID: ihCodex}) // the same, handed on since
		started(46, 0, ihHere, old)
		seed(model.Task{ID: 47, WorkspaceID: ihThere, Status: "ongoing", UpdatedAt: late}) // moved
		started(47, ihClaude, ihThere, old)
		wrote(47, ihClaude, ihHere, "agent")
		seed(model.Task{ID: 48, WorkspaceID: ihThere, Status: "ongoing", UpdatedAt: late}) // the supervisor wrote there
		started(48, ihClaude, ihThere, old)
		wrote(48, 0, ihHere, "human")
		seed(model.Task{ID: 49, WorkspaceID: ihHere, Status: "ongoing", AgentID: ihClaude}) // started since
		started(49, ihClaude, ihHere, asked.Add(time.Second))
		if got, want := inHand(t, r, since, asked), []string{"40+", "41", "42+", "43", "44", "45+", "46+", "47+", "48", "49+!"}; !slices.Equal(got, want) {
			t.Errorf("taken up %v, want %v", got, want)
		}

		// From before the column that names the agent.
		if err := db.Model(&model.Task{}).Where("id = ?", 45).UpdateColumn("agent_id", gorm.Expr("NULL")).Error; err != nil {
			t.Fatal(err)
		}
		if got := inHand(t, r, since, asked); !slices.Contains(got, "45+") {
			t.Errorf("listed %v, want 45 as taken up", got)
		}

		// An agent of no known name.
		if _, err := r.ListTasksInHand(context.Background(), ihHere, ihUser, nil, since, asked); err != nil {
			t.Errorf("with no agent: %v", err)
		}
		back := asked.Add(-time.Hour)
		seed(model.Task{ID: 50, WorkspaceID: ihHere, Status: "blocked", AgentID: ihClaude, AllowAllCommands: true, UpdatedAt: late, GivenBackAt: &back})
		tasks, err := r.ListTasksInHand(context.Background(), ihHere, ihUser, []int64{ihClaude}, since, asked)
		i := slices.IndexFunc(tasks, func(task TaskInHand) bool { return task.ID == 50 })
		if err != nil || i < 0 {
			t.Fatalf("listed %+v, %v; want 50 in it", tasks, err)
		}
		if g := tasks[i]; g.WorkspaceID != ihHere || g.AgentID != ihClaude || g.Status != "blocked" || g.Assignee != "agent" || !g.AllowAllCommands ||
			g.UpdatedAt.Sub(late).Abs() > time.Millisecond || g.GivenBackAt == nil || g.GivenBackAt.Sub(back).Abs() > time.Millisecond {
			t.Errorf("read %+v", g)
		}
	})
}

// The clocks go back: what is later may read as earlier.
func TestTasksInHandOverAClockChange(t *testing.T) {
	summer, winter := time.FixedZone("", 2*3600), time.FixedZone("", 3600)
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateTaskTables(t, db)
		asked := time.Date(2026, 10, 25, 1, 5, 0, 0, time.UTC)
		since := asked.Add(-ihMinutes * time.Minute)
		for id, at := range map[int64]time.Time{1: since.Add(time.Minute), 2: since.Add(-time.Minute)} {
			for i, zone := range []*time.Location{summer, winter} {
				id := id + int64(10*i)
				for _, row := range []any{
					&model.Task{ID: id, WorkspaceID: ihHere, UserID: ihUser, Status: "completed", UpdatedAt: at.In(zone)},
					&model.Task{ID: 100 + id, WorkspaceID: ihHere, UserID: ihUser, Status: "ongoing", UpdatedAt: at.In(zone)},
					&model.TaskStateTransition{TaskID: 100 + id, UserID: ihUser, ToState: model.TaskStateOngoing, CreatedAt: asked.Add(at.Sub(since)).In(zone)},
				} {
					if err := db.Create(row).Error; err != nil {
						t.Fatal(err)
					}
				}
			}
		}
		for _, zone := range []*time.Location{summer, winter} {
			if got, want := inHand(t, r, since.In(zone), asked.In(zone)), []string{"1", "101!", "102", "11", "111!", "112"}; !slices.Equal(got, want) {
				t.Errorf("in hand %v, want %v", got, want)
			}
		}
	})
}

func TestTasksInHandNotRead(t *testing.T) {
	for _, table := range []string{"tasks", "task_state_transitions"} {
		db, r := crudDB(t)
		mustCreate(t, db, &model.Task{ID: 1, WorkspaceID: ihHere, UserID: ihUser, Status: "ongoing"})
		if table == "tasks" {
			failAll(t, db)
		} else if err := db.Callback().Query().Before("gorm:query").Register("test:fail-query", func(tx *gorm.DB) { _ = tx.AddError(errInjected) }); err != nil {
			t.Fatal(err)
		}
		_, err := r.ListTasksInHand(context.Background(), ihHere, ihUser, nil, time.Now(), time.Now())
		wantInjected(t, table, err)
	}
}

// As the writes really leave it: a task the agent worked on, moved away or
// handed on, is listed as one it had.
func TestATaskMovedOrHandedOnStaysInHand(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateTaskTables(t, db)
		ctx := attribution.WithAgent(attribution.WithWorkspace(context.Background(), ihHere), attribution.Agent{ID: ihClaude})
		long := time.Now().Add(-time.Hour)
		for id := range int64(2) {
			if err := db.Create(&model.Task{ID: id + 1, WorkspaceID: ihHere, UserID: ihUser, Status: "notstarted", Assignee: "agent", AgentID: ihClaude, UpdatedAt: long}).Error; err != nil {
				t.Fatal(err)
			}
			if _, err := r.UpdateTask(ctx, model.Task{ID: id + 1, WorkspaceID: ihHere, Status: "ongoing"}, "Status"); err != nil {
				t.Fatal(err)
			}
			if err := r.CreateMessage(ctx, model.Message{ID: id + 1, TaskID: id + 1, UserID: ihUser, Sender: "agent", Text: "on it"}); err != nil {
				t.Fatal(err)
			}
		}
		now := time.Now()
		if _, err := r.UpdateTask(context.Background(), model.Task{ID: 1, WorkspaceID: ihThere, UpdatedAt: now}, "WorkspaceID", RestartIfOngoing); err != nil {
			t.Fatal(err)
		}
		if _, err := r.UpdateTask(context.Background(), model.Task{ID: 2, WorkspaceID: ihHere, AgentID: ihCodex, Status: "notstarted", UpdatedAt: now}, "AgentID", "Status"); err != nil {
			t.Fatal(err)
		}
		asked := time.Now()
		if got, want := inHand(t, r, asked.Add(-ihMinutes*time.Minute), asked), []string{"1+", "2+"}; !slices.Equal(got, want) {
			t.Errorf("in hand %v, want %v", got, want)
		}
	})
}
