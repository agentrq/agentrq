// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

// A move cancels what of the task waits for the person, in the same write:
// whoever was asked for it works in the workspace the task leaves.
func TestMovingATaskCancelsItsWaitingCards(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateTaskTables(t, db)
		ctx := context.Background()
		if err := db.Create(&model.Task{ID: 1, WorkspaceID: 5, UserID: 7, Status: "ongoing"}).Error; err != nil {
			t.Fatal(err)
		}
		cards := []string{
			`{"type":"permission_request","requestId":"waiting","status":"pending"}`,
			`{"type":"permission_request","requestId":"held","status":"allow","heldForAgent":true}`,
			`{"type":"permission_request","requestId":"allowed","status":"allow"}`,
			`{"type":"elicitation_request","requestId":"question","status":"pending"}`,
		}
		for i, metadata := range cards {
			if err := db.Create(&model.Message{ID: int64(100 + i), TaskID: 1, UserID: 7, Sender: "agent", Text: "card", Metadata: datatypes.JSON(metadata)}).Error; err != nil {
				t.Fatal(err)
			}
		}

		for i, status := range []string{"pending", "allowed", "running"} {
			if err := db.Create(&model.ToolCall{ID: int64(200 + i), TaskID: 1, WorkspaceID: 5, ToolName: "Bash", Status: status}).Error; err != nil {
				t.Fatal(err)
			}
		}

		moved, err := r.UpdateTask(ctx, model.Task{ID: 1, WorkspaceID: 6, UpdatedAt: time.Now()}, "WorkspaceID")
		if err != nil || !slices.Equal(moved.ClosedCards, []int64{100, 101, 103}) {
			t.Fatalf("closed %v, %v; want the three that waited", moved.ClosedCards, err)
		}
		messages, err := r.ListMessages(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		slices.SortFunc(messages, func(a, b model.Message) int { return int(a.ID - b.ID) })
		var got []string
		for _, m := range messages {
			var md map[string]any
			if err := json.Unmarshal(m.Metadata, &md); err != nil {
				t.Fatal(err)
			}
			got = append(got, md["status"].(string)+" "+stringOf(md["taskClosed"]))
		}
		if want := []string{"cancelled moved", "cancelled moved", "allow ", "cancel moved"}; !slices.Equal(got, want) {
			t.Errorf("cards say %q, want %q", got, want)
		}
		var rows []string
		if err := db.Model(&model.ToolCall{}).Where("task_id = ?", 1).Order("id").Pluck("status", &rows).Error; err != nil {
			t.Fatal(err)
		}
		if want := []string{"cancelled", "allowed", "running"}; !slices.Equal(rows, want) {
			t.Errorf("tool calls say %q, want %q", rows, want)
		}
	})
}

// A task whose waiting cards can't be ended is not moved either.
func TestATaskStaysPutIfItsWaitingCantEnd(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateTaskTables(t, db)
		boom := errors.New("boom")
		var failing string
		fail := func(table string) func(*gorm.DB) {
			return func(tx *gorm.DB) {
				if failing == table && tx.Statement.Table == table {
					_ = tx.AddError(boom)
				}
			}
		}
		if err := errors.Join(
			db.Callback().Query().Before("gorm:query").Register("test:fail", fail("task_state_transitions")),
			db.Callback().Update().Before("gorm:update").Register("test:fail", fail("messages")),
			// Only the write that gives the closings to the new workspace.
			db.Callback().Update().Before("gorm:update").Register("test:fail_closings", func(tx *gorm.DB) {
				if set, ok := tx.Statement.Dest.(map[string]any); ok && failing == "closings" && set["by_workspace_id"] != nil {
					_ = tx.AddError(boom)
				}
			}),
			db.Create(&model.Task{ID: 1, WorkspaceID: 5, UserID: 7, Status: "ongoing"}).Error,
			db.Create(&model.Message{ID: 1, TaskID: 1, Metadata: datatypes.JSON(`{"type":"permission_request","status":"pending"}`)}).Error,
		); err != nil {
			t.Fatal(err)
		}
		// Its cards cannot be written, what the task then waits on read, or its
		// closings given to the new workspace.
		for _, table := range []string{"messages", "task_state_transitions", "closings"} {
			failing = table
			if _, err := r.UpdateTask(context.Background(), model.Task{ID: 1, WorkspaceID: 6, UpdatedAt: time.Now()}, "WorkspaceID"); !errors.Is(err, boom) {
				t.Errorf("%s failing: %v", table, err)
			}
			failing = ""
			var m model.Task
			if err := db.Take(&m, int64(1)).Error; err != nil || m.WorkspaceID != 5 {
				t.Errorf("after %s failed the task is in %d, %v", table, m.WorkspaceID, err)
			}
		}
	})
}

func stringOf(v any) string {
	s, _ := v.(string)
	return s
}
