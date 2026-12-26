// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"

	"gorm.io/datatypes"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func TestMergeMessageMetadata(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		const taskID = 100
		if err := db.AutoMigrate(&model.Task{}, &model.Message{}, &model.TaskStateTransition{}); err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&model.Task{ID: taskID, WorkspaceID: 10, UserID: 1, Title: "t", Status: "ongoing"}).Error; err != nil {
			t.Fatal(err)
		}
		message := func(id int64, metadata string) {
			t.Helper()
			m := model.Message{ID: id, TaskID: taskID, UserID: 1, Sender: "agent", Text: "text"}
			if metadata != "" {
				m.Metadata = datatypes.JSON(metadata)
			}
			if err := db.Create(&m).Error; err != nil {
				t.Fatal(err)
			}
		}
		card := func(id int64) string {
			t.Helper()
			var m model.Message
			if err := db.Where("id = ?", id).Take(&m).Error; err != nil {
				t.Fatal(err)
			}
			return string(m.Metadata)
		}
		set := func(key string, value any) func(map[string]any) error {
			return func(c map[string]any) error { c[key] = value; return nil }
		}
		states := func() []string {
			t.Helper()
			var rows []model.TaskStateTransition
			if err := db.Where("task_id = ?", taskID).Order("created_at, id").Find(&rows).Error; err != nil {
				t.Fatal(err)
			}
			var s []string
			for _, row := range rows {
				s = append(s, fmt.Sprint(row.ToState))
			}
			return s
		}

		t.Run("keeps the rest of the card", func(t *testing.T) {
			message(1, `{"type":"permission_request","toolName":"Bash"}`)
			m, err := r.MergeMessageMetadata(ctx, taskID, 1, set("delivered", true))
			const want = `{"delivered":true,"toolName":"Bash","type":"permission_request"}`
			if err != nil || string(m.Metadata) != want || m.Text != "text" {
				t.Fatalf("m = %+v, err = %v", m, err)
			}
			var got, expected map[string]any
			if json.Unmarshal([]byte(card(1)), &got) != nil || json.Unmarshal([]byte(want), &expected) != nil || fmt.Sprint(got) != fmt.Sprint(expected) {
				t.Errorf("stored %s", card(1))
			}
		})

		t.Run("a message with no card", func(t *testing.T) {
			for id, stored := range map[int64]string{2: "", 3: "null"} {
				message(id, stored)
				m, err := r.MergeMessageMetadata(ctx, taskID, id, set("a", 1))
				if err != nil || string(m.Metadata) != `{"a":1}` {
					t.Errorf("stored %q: metadata %s, err %v", stored, m.Metadata, err)
				}
			}
		})

		t.Run("not found", func(t *testing.T) {
			message(4, `{}`)
			for _, at := range [][2]int64{{taskID, 999}, {taskID + 1, 4}} {
				_, err := r.MergeMessageMetadata(ctx, at[0], at[1], func(map[string]any) error {
					t.Error("changed a message that is not the task's")
					return nil
				})
				if !errors.Is(err, ErrNotFound) {
					t.Errorf("task %d message %d: err %v", at[0], at[1], err)
				}
			}
		})

		t.Run("nothing is written when it cannot be done", func(t *testing.T) {
			refused := errors.New("refused")
			cancelled, cancel := context.WithCancel(ctx)
			cancel()
			for name, tc := range map[string]struct {
				id     int64
				stored string
				ctx    context.Context
				change func(map[string]any) error
			}{
				"metadata that is not an object": {5, `["a"]`, ctx, set("a", 1)},
				"a change that refuses":          {6, `{"a":0}`, ctx, func(c map[string]any) error { c["a"] = 1; return refused }},
				"a value that is not JSON":       {7, `{"a":0}`, ctx, set("a", func() {})},
				"a caller that has gone":         {8, `{"a":0}`, cancelled, set("a", 1)},
			} {
				message(tc.id, tc.stored)
				before := card(tc.id)
				m, err := r.MergeMessageMetadata(tc.ctx, taskID, tc.id, tc.change)
				if err == nil || m.ID != 0 {
					t.Errorf("%s: m = %+v, err = %v", name, m, err)
				}
				if after := card(tc.id); after != before {
					t.Errorf("%s: %s became %s", name, before, after)
				}
			}
		})

		t.Run("a failed read", func(t *testing.T) {
			failed := errors.New("database unavailable")
			if err := db.Callback().Query().Before("gorm:query").Register("fail", func(tx *gorm.DB) { _ = tx.AddError(failed) }); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = db.Callback().Query().Remove("fail") }()
			if _, err := r.MergeMessageMetadata(ctx, taskID, 1, set("a", 1)); !errors.Is(err, failed) {
				t.Errorf("err = %v", err)
			}
		})

		t.Run("a failed write", func(t *testing.T) {
			message(9, `{"a":0}`)
			failed := errors.New("disk full")
			if err := db.Callback().Update().Before("gorm:update").Register("fail", func(tx *gorm.DB) { _ = tx.AddError(failed) }); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = db.Callback().Update().Remove("fail") }()
			if _, err := r.MergeMessageMetadata(ctx, taskID, 9, set("a", 1)); !errors.Is(err, failed) {
				t.Errorf("err = %v", err)
			}
		})

		t.Run("a question starts and ends the wait on the human", func(t *testing.T) {
			message(10, `{"type":"permission_request"}`)
			for _, step := range []struct{ status, want string }{{"pending", fmt.Sprint(model.TaskStateNeedsInput)}, {"allow", fmt.Sprint(model.TaskStateOngoing)}} {
				before := len(states())
				if _, err := r.MergeMessageMetadata(ctx, taskID, 10, set("status", step.status)); err != nil {
					t.Fatal(err)
				}
				after := states()
				if len(after) != before+1 || after[len(after)-1] != step.want {
					t.Errorf("status %s: states %v", step.status, after)
				}
			}
		})

		// Each of two answers must see the other, or both record a wait that
		// is over. Postgres only shows it: SQLite has one writer.
		t.Run("two questions answered at once", func(t *testing.T) {
			if err := db.Where("task_id = ?", taskID).Delete(&model.Message{}).Error; err != nil {
				t.Fatal(err)
			}
			for round := range int64(30) {
				ids := []int64{200 + 2*round, 201 + 2*round}
				for _, id := range ids {
					message(id, `{"type":"permission_request"}`)
					if _, err := r.MergeMessageMetadata(ctx, taskID, id, set("status", "pending")); err != nil {
						t.Fatal(err)
					}
				}
				var wg sync.WaitGroup
				for _, id := range ids {
					wg.Go(func() {
						if _, err := r.MergeMessageMetadata(ctx, taskID, id, set("status", "allow")); err != nil {
							t.Errorf("answer %d: %v", id, err)
						}
					})
				}
				wg.Wait()
				if s := states(); s[len(s)-1] != fmt.Sprint(model.TaskStateOngoing) {
					t.Fatalf("round %d: still waiting after both answers: %v", round, s)
				}
			}
		})

		// Two changes at once: each reads the card the other left.
		t.Run("changes at once", func(t *testing.T) {
			message(11, `{"first":true}`)
			const writers = 16
			var wg sync.WaitGroup
			for i := range writers {
				wg.Go(func() {
					if _, err := r.MergeMessageMetadata(ctx, taskID, 11, set(fmt.Sprintf("k%d", i), i)); err != nil {
						t.Errorf("writer %d: %v", i, err)
					}
				})
			}
			wg.Wait()
			var got map[string]any
			if err := json.Unmarshal([]byte(card(11)), &got); err != nil || len(got) != writers+1 {
				t.Errorf("%d keys, want %d: %s", len(got), writers+1, card(11))
			}
		})
	})
}
