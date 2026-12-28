// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"slices"
	"testing"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/attribution"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// An agent's write of a status loses to a close somebody else made, however
// lately the agent read the task.
func TestUpdateTaskByAgent(t *testing.T) {
	const own, other = int64(7), int64(8)
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		if err := db.AutoMigrate(&model.Task{}, &model.Message{}, &model.TaskStateTransition{}, &model.TaskLatency{}, &model.ToolCall{}); err != nil {
			t.Fatal(err)
		}
		ctx := context.Background()
		asAgent := attribution.WithWorkspace(ctx, own)
		// Closed before the history was kept: nobody's close to hold to.
		mustCreate(t, db, &model.Task{ID: 99, UserID: 1, WorkspaceID: own, Status: "completed"})
		if _, err := r.UpdateTaskByAgent(asAgent, model.Task{ID: 99, UserID: 1, WorkspaceID: own, Status: "ongoing"}, "Status"); err != nil {
			t.Errorf("a close with no history: %v", err)
		}
		for i, tc := range []struct {
			name    string
			closed  context.Context // nil for a task nobody closed
			refused bool
		}{
			{"open", nil, false},
			{"closed by its own agent", asAgent, false},
			{"closed by a person", ctx, true},
			{"closed by the supervisor", attribution.WithWorkspace(ctx, other), true},
		} {
			id := int64(100 + i)
			mustCreate(t, db, &model.Task{ID: id, UserID: 1, WorkspaceID: own, Status: "ongoing"})
			read := model.Task{ID: id, UserID: 1, WorkspaceID: own, Status: "ongoing"}
			if tc.closed != nil {
				closed := read
				closed.Status = "rejected"
				if _, err := r.UpdateTask(tc.closed, closed, "Status"); err != nil {
					t.Fatal(err)
				}
			}
			read.Status = "blocked"
			_, err := r.UpdateTaskByAgent(asAgent, read, "Status")
			var closed *TaskClosedError
			if errors.As(err, &closed) != tc.refused || !tc.refused && err != nil {
				t.Errorf("%s: %v", tc.name, err)
			}
			var stored model.Task
			if err := db.Take(&stored, "id = ?", id).Error; err != nil {
				t.Fatal(err)
			}
			if want := map[bool]string{true: "rejected", false: "blocked"}[tc.refused]; stored.Status != want {
				t.Errorf("%s: stored %s, want %s", tc.name, stored.Status, want)
			}
		}
	})
}

// A close somebody else makes ends what waited for the agent, and keeps the
// note written with it. An agent's own close leaves it all waiting.
func TestAPersonsCloseDropsWhatWaited(t *testing.T) {
	const own = int64(7)
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		if err := db.AutoMigrate(&model.Task{}, &model.Message{}, &model.TaskStateTransition{}, &model.TaskLatency{}, &model.ToolCall{}); err != nil {
			t.Fatal(err)
		}
		ctx := context.Background()
		for i, tc := range []struct {
			name string
			by   context.Context
			want []int64
		}{
			{"a person", ctx, []int64{3}},
			{"its own agent", attribution.WithWorkspace(ctx, own), []int64{2, 3}},
		} {
			id := int64(200 + i)
			task := model.Task{ID: id, UserID: 1, WorkspaceID: own, Status: "ongoing"}
			mustCreate(t, db, &task)
			base := id * 10
			mustCreate(t, db, &model.Message{ID: base + 2, TaskID: id, Sender: "human", Text: "earlier", WaitsForAgent: true})
			task.Status = "rejected"
			note := model.Message{ID: base + 3, TaskID: id, Sender: "human", Text: "because", WaitsForAgent: true}
			if _, err := r.PostMessage(tc.by, note, task, "Status"); err != nil {
				t.Fatal(err)
			}
			waiting, err := r.ListWaitingMessages(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			var got []int64
			for _, m := range waiting {
				got = append(got, m.ID-base)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("%s: waiting %v, want %v", tc.name, got, tc.want)
			}
			// What no longer waits is kept, marked, for the person to send.
			var earlier model.Message
			if err := db.Take(&earlier, "id = ?", base+2).Error; err != nil {
				t.Fatal(err)
			}
			if dropped := !slices.Contains(tc.want, 2); earlier.NotDelivered != dropped {
				t.Errorf("%s: not delivered %v, want %v", tc.name, earlier.NotDelivered, dropped)
			}
		}
	})
}
