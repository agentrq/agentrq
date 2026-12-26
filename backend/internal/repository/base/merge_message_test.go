// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/datatypes"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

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
			// On SQLite the lock is a write too.
			for before := range 3 {
				writes := 0
				if err := db.Callback().Update().Before("gorm:update").Register("fail", func(tx *gorm.DB) {
					if writes++; writes > before {
						_ = tx.AddError(failed)
					}
				}); err != nil {
					t.Fatal(err)
				}
				_, err := r.MergeMessageMetadata(ctx, taskID, 9, set("a", 1))
				if err := db.Callback().Update().Remove("fail"); err != nil {
					t.Fatal(err)
				}
				if writes > before != errors.Is(err, failed) {
					t.Errorf("after %d writes: err = %v", before, err)
				}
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

// A card is answered while its task is held, as a workspace's id reset holds
// its tasks and then takes their messages: were the answer to wait for the
// task, each would wait for the other.
func TestAnswerWaitsForNoTask(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		if db.Name() != "postgres" {
			t.Skip("SQLite has one writer")
		}
		if err := db.AutoMigrate(&model.Task{}, &model.Message{}, &model.TaskStateTransition{}); err != nil {
			t.Fatal(err)
		}
		for _, row := range []any{
			&model.Task{ID: 100, WorkspaceID: 10, UserID: 1, Title: "t", Status: "ongoing"},
			&model.Message{ID: 1, TaskID: 100, UserID: 1, Sender: "agent", Metadata: datatypes.JSON(`{"status":"pending"}`)},
		} {
			if err := db.Create(row).Error; err != nil {
				t.Fatal(err)
			}
		}
		err := db.Transaction(func(reset *gorm.DB) error {
			if err := reset.Model(&model.Task{}).Where("id = ?", 100).UpdateColumn("workspace_id", 11).Error; err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if _, err := r.MergeMessageMetadata(ctx, 100, 1, func(c map[string]any) error { c["status"] = "allow"; return nil }); err != nil {
				return fmt.Errorf("answer: %w", err)
			}
			return reset.Model(&model.Message{}).Where("task_id = ?", 100).UpdateColumn("by_workspace_id", 11).Error
		})
		if err != nil {
			t.Error(err)
		}
	})
}

// An operator's own _pragma DSN has no _txlock=immediate. A card's change
// waits its turn there too, and does not end in "database is locked".
func TestCardChangesWaitOnAnOwnPragmaDSN(t *testing.T) {
	db := openSharedDB(t, sqlite.Open("file:"+filepath.Join(t.TempDir(), "agentrq.db")+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)"))
	if err := db.AutoMigrate(&model.Task{}, &model.Message{}, &model.TaskStateTransition{}); err != nil {
		t.Fatal(err)
	}
	r, ctx := New(&mockDB{db: db}), context.Background()
	if err := db.Create(&model.Message{ID: 1, TaskID: 100, Metadata: datatypes.JSON(`{}`)}).Error; err != nil {
		t.Fatal(err)
	}
	const writers, each = 6, 15
	var wg sync.WaitGroup
	for w := range writers {
		wg.Go(func() {
			for n := range each {
				key := fmt.Sprintf("k%d", w*each+n)
				_, err := r.MergeMessageMetadata(ctx, 100, 1, func(c map[string]any) error { c[key] = true; return nil })
				if err != nil {
					t.Errorf("merge: %v", err)
				}
				if err := r.EditMessage(ctx, 100, 1, func(m model.Message) (string, []byte, error) { return m.Text + ".", m.Metadata, nil }); err != nil {
					t.Errorf("edit: %v", err)
				}
				if err := r.AnswerCard(ctx, 100, 1, func(model.Message) (model.Message, []byte, error) {
					return model.Message{ID: int64(1000 + w*each + n), TaskID: 100, Sender: "human"}, []byte(`true`), nil
				}); err != nil {
					t.Errorf("answer: %v", err)
				}
			}
		})
	}
	wg.Wait()
	m, err := r.SystemGetMessage(ctx, 1)
	var card map[string]any
	if err != nil || json.Unmarshal(m.Metadata, &card) != nil || len(card) != writers*each+1 || len(m.Text) != writers*each {
		t.Errorf("%d keys, %d edits, err %v", len(card), len(m.Text), err)
	}
}

// A wait that cannot be locked is not worked out. The Postgres is one that is
// not there.
func TestSyncNeedsInputLocksFirst(t *testing.T) {
	db, err := gorm.Open(postgres.New(postgres.Config{DSN: "host=127.0.0.1 port=1 connect_timeout=1"}), &gorm.Config{DisableAutomaticPing: true, Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if err := syncNeedsInput(db, 100); err == nil {
		t.Error("worked out without its lock")
	}
}
