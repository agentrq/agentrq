// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

func migrateTaskTables(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := db.AutoMigrate(&model.Task{}, &model.Message{}, &model.ToolCall{}, &model.TaskStateTransition{}, &model.TaskLatency{}, &model.TaskAgentSession{}); err != nil {
		t.Fatal(err)
	}
}

// Completing or rejecting a task closes what of it waits for a permission, in
// the same write, and nothing else.
func TestClosingATaskClosesItsWaitingCards(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateTaskTables(t, db)
		ctx := context.Background()
		cards := []struct {
			metadata string
			closed   bool
		}{
			{`{"type":"permission_request","requestId":"waiting","status":"pending"}`, true},
			{`{"type":"permission_request","requestId":"held","status":"allow","heldForAgent":true}`, true},
			{`{"type":"permission_request","requestId":"held always","status":"allow_always","heldForAgent":true}`, true},
			{`{"type":"permission_request","requestId":"held no","status":"deny","heldForAgent":true}`, false},
			{`{"type":"permission_request","requestId":"allowed","status":"allow"}`, false},
			{`{"type":"permission_request","requestId":"taken","status":"allow","heldForAgent":false}`, false},
			{`{"type":"permission_request","requestId":"cancelled","status":"cancelled"}`, false},
			{`{"type":"elicitation_request","requestId":"question","status":"pending"}`, true},
			{`{"type":"elicitation_request","requestId":"answered","status":"accept","heldForAgent":true}`, true},
			{`{"type":"elicitation_request","requestId":"declined","status":"decline","heldForAgent":true}`, false},
			{`{"type":"elicitation_request","requestId":"had","status":"accept"}`, false},
			{`{"type":"a2ui","requestId":"a card","status":"pending"}`, false},
			{``, false},
		}
		for n, status := range []string{"rejected", "completed"} {
			taskID, other := int64(100*n+1), int64(100*n+2)
			for _, id := range []int64{taskID, other} {
				if err := db.Create(&model.Task{ID: id, WorkspaceID: 5, UserID: 7, Status: "ongoing"}).Error; err != nil {
					t.Fatal(err)
				}
			}
			var want []int64
			for i, c := range cards {
				m := model.Message{ID: taskID*100 + int64(i), TaskID: taskID, UserID: 7, Sender: "agent", Text: "card"}
				if c.metadata != "" {
					m.Metadata = datatypes.JSON(c.metadata)
				}
				if err := db.Create(&m).Error; err != nil {
					t.Fatal(err)
				}
				if c.closed {
					want = append(want, m.ID)
				}
			}
			elsewhere := model.Message{ID: taskID*100 + 99, TaskID: other, Metadata: datatypes.JSON(cards[0].metadata)}
			if err := db.Create(&elsewhere).Error; err != nil {
				t.Fatal(err)
			}

			// A move that closes nothing leaves them all.
			updated, err := r.UpdateTask(ctx, model.Task{ID: taskID, Status: "blocked", UpdatedAt: time.Now()}, "Status")
			if err != nil || len(updated.ClosedCards) != 0 {
				t.Fatalf("blocked: closed %v, %v", updated.ClosedCards, err)
			}
			updated, err = r.UpdateTask(ctx, model.Task{ID: taskID, Status: status, UpdatedAt: time.Now()}, "Status")
			if err != nil || !slices.Equal(updated.ClosedCards, want) {
				t.Fatalf("%s: closed %v, %v; want %v", status, updated.ClosedCards, err, want)
			}

			messages, err := r.ListMessages(ctx, taskID)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range messages {
				i := int(m.ID - taskID*100)
				var got, was map[string]any
				_ = json.Unmarshal(m.Metadata, &got)
				_ = json.Unmarshal([]byte(cards[i].metadata), &was)
				if cards[i].closed {
					closedAs := "deny"
					if was["type"] == "elicitation_request" {
						closedAs = "cancel"
					}
					if got["status"] != closedAs || got["taskClosed"] != status || got["requestId"] != was["requestId"] {
						t.Errorf("%s: card %v became %v", status, was["requestId"], got)
					}
				} else if got["status"] != was["status"] || got["taskClosed"] != nil {
					t.Errorf("%s: card %v was changed to %v", status, was["requestId"], got)
				}
			}
			var untouched model.Message
			if err := db.Take(&untouched, elsewhere.ID).Error; err != nil {
				t.Fatal(err)
			}
			var got map[string]any
			_ = json.Unmarshal(untouched.Metadata, &got)
			if got["status"] != "pending" {
				t.Errorf("another task's card: %v", got)
			}
			// The history says closed, not waiting on the person.
			var last model.TaskStateTransition
			if err := db.Where("task_id = ?", taskID).Order("created_at desc, id desc").Take(&last).Error; err != nil || last.ToState != model.TaskStateFromStatus(status) {
				t.Errorf("%s: last state %v, %v", status, last.ToState, err)
			}
		}
	})
}

// A task whose waiting cards can't be closed is not closed either.
func TestATaskStaysOpenIfItsCardsCantBeClosed(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateTaskTables(t, db)
		ctx := context.Background()
		boom := errors.New("boom")
		var failing string
		fail := func(kind string) func(*gorm.DB) {
			return func(tx *gorm.DB) {
				if failing == kind && tx.Statement.Table == "messages" {
					_ = tx.AddError(boom)
				}
			}
		}
		if err := errors.Join(
			db.Callback().Query().Before("gorm:query").Register("test:fail", fail("read")),
			db.Callback().Update().Before("gorm:update").Register("test:fail", fail("write")),
			db.Create(&model.Task{ID: 1, WorkspaceID: 5, UserID: 7, Status: "ongoing"}).Error,
			db.Create(&model.Message{ID: 1, TaskID: 1, Metadata: datatypes.JSON(`{"type":"permission_request","status":"pending"}`)}).Error,
		); err != nil {
			t.Fatal(err)
		}
		for _, kind := range []string{"read", "write"} {
			failing = kind
			if _, err := r.UpdateTask(ctx, model.Task{ID: 1, Status: "rejected", UpdatedAt: time.Now()}, "Status"); !errors.Is(err, boom) {
				t.Errorf("a failed %s: %v", kind, err)
			}
			failing = ""
			var m model.Task
			if err := db.Take(&m, int64(1)).Error; err != nil || m.Status != "ongoing" {
				t.Errorf("after a failed %s the task is %s, %v", kind, m.Status, err)
			}
		}
	})
}

func TestDecideTask(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateTaskTables(t, db)
		ctx := context.Background()
		var next int64
		decide := func(taskID int64, status string) error {
			next++
			_, err := r.DecideTask(ctx, model.Message{ID: next, CreatedAt: time.Now(), TaskID: taskID, UserID: 7, Sender: "human", Text: status},
				model.Task{ID: taskID, UpdatedAt: time.Now(), Status: status}, "Status")
			return err
		}
		stored := func(taskID int64) (string, int64) {
			var m model.Task
			if err := db.Take(&m, taskID).Error; err != nil {
				t.Fatal(err)
			}
			return m.Status, countRows(db, &model.Message{}, "task_id = ?", taskID)
		}
		for n, closed := range []string{"rejected", "completed"} {
			id := int64(n + 1)
			if err := db.Create(&model.Task{ID: id, WorkspaceID: 5, UserID: 7, Status: "notstarted"}).Error; err != nil {
				t.Fatal(err)
			}
			if _, err := r.UpdateTask(ctx, model.Task{ID: id, Status: closed, UpdatedAt: time.Now()}, "Status"); err != nil {
				t.Fatal(err)
			}
			// Refused whatever was read before: nothing is written.
			for _, to := range []string{"ongoing", "rejected"} {
				var refusal *TaskClosedError
				if err := decide(id, to); !errors.As(err, &refusal) || refusal.Status != closed || err.Error() != "the task is already "+closed {
					t.Errorf("%s of a %s task: %v", to, closed, err)
				}
			}
			if status, messages := stored(id); status != closed || messages != 0 {
				t.Errorf("a %s task is %s with %d messages", closed, status, messages)
			}
			// Reopened on purpose, it is decided on again.
			if _, err := r.UpdateTask(ctx, model.Task{ID: id, Status: "notstarted", UpdatedAt: time.Now()}, "Status"); err != nil {
				t.Fatal(err)
			}
			if err := decide(id, "ongoing"); err != nil {
				t.Fatal(err)
			}
			if status, messages := stored(id); status != "ongoing" || messages != 1 {
				t.Errorf("reopened: %s with %d messages", status, messages)
			}
		}
		if err := decide(99, "ongoing"); !errors.Is(err, ErrNotFound) {
			t.Errorf("a task that is gone: %v", err)
		}
	})
}

// An approval and a rejection at once: whichever comes first, the task ends
// rejected, as an approval never follows a rejection.
func TestDecideTask_AtOnce(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateTaskTables(t, db)
		ctx := context.Background()
		for id := int64(1); id <= 20; id++ {
			if err := db.Create(&model.Task{ID: id, WorkspaceID: 5, UserID: 7, Status: "notstarted"}).Error; err != nil {
				t.Fatal(err)
			}
			var wg sync.WaitGroup
			for n, status := range []string{"ongoing", "rejected"} {
				wg.Go(func() {
					_, err := r.DecideTask(ctx, model.Message{ID: id*10 + int64(n), CreatedAt: time.Now(), TaskID: id, UserID: 7, Sender: "human"},
						model.Task{ID: id, UpdatedAt: time.Now(), Status: status}, "Status")
					var refusal *TaskClosedError
					if err != nil && (status != "ongoing" || !errors.As(err, &refusal)) {
						t.Errorf("task %d, %s: %v", id, status, err)
					}
				})
			}
			wg.Wait()
			var m model.Task
			if err := db.Take(&m, id).Error; err != nil || m.Status != "rejected" {
				t.Fatalf("task %d is %s, %v", id, m.Status, err)
			}
		}
	})
}
