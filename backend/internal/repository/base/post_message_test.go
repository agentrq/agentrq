// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"gorm.io/gorm"
)

func postMessageRepos(t *testing.T) map[string]*repository {
	repos := editRepos(t)
	for _, r := range repos {
		db := r.conn(context.Background())
		tables := []any{&model.Task{}, &model.TaskStateTransition{}, &model.TaskLatency{}}
		if err := db.Migrator().DropTable(tables...); err != nil {
			t.Fatal(err)
		}
		if err := db.AutoMigrate(tables...); err != nil {
			t.Fatal(err)
		}
	}
	return repos
}

func TestPostMessage(t *testing.T) {
	ctx := context.Background()
	for name, r := range postMessageRepos(t) {
		t.Run(name, func(t *testing.T) {
			for id := int64(1); id <= 2; id++ {
				if err := r.conn(ctx).Create(&model.Task{ID: id, WorkspaceID: 5, UserID: 7, Status: "completed"}).Error; err != nil {
					t.Fatal(err)
				}
			}
			count := func(want int64) {
				t.Helper()
				var n int64
				if err := r.conn(ctx).Model(&model.Message{}).Count(&n).Error; err != nil || n != want {
					t.Fatalf("%d messages, %v; want %d", n, err, want)
				}
			}
			status := func(want string) {
				t.Helper()
				var got model.Task
				if err := r.conn(ctx).Take(&got, 1).Error; err != nil || got.Status != want {
					t.Fatalf("status %q, %v; want %q", got.Status, err, want)
				}
			}
			post := func(id, taskID int64, key, status string) error {
				_, err := r.PostMessage(ctx, model.Message{ID: id, CreatedAt: time.Now(), TaskID: taskID, UserID: 7, Sender: "human", Text: "hi", ClientKey: key},
					model.Task{ID: taskID, UpdatedAt: time.Now(), Status: status}, "Status")
				return err
			}

			if has, err := r.HasMessage(ctx, 1, "k"); has || err != nil {
				t.Fatalf("has it before it came: %v, %v", has, err)
			}
			if err := post(1, 1, "k", "ongoing"); err != nil {
				t.Fatal(err)
			}
			count(1)
			status("ongoing")
			if has, err := r.HasMessage(ctx, 1, "k"); !has || err != nil {
				t.Fatalf("does not have it: %v, %v", has, err)
			}
			if has, _ := r.HasMessage(ctx, 2, "k"); has {
				t.Fatal("another task has it")
			}

			// Again: refused, and its change of the task with it.
			if err := post(2, 1, "k", "blocked"); !errors.Is(err, gorm.ErrDuplicatedKey) {
				t.Fatalf("the same key again: %v", err)
			}
			count(1)
			status("ongoing")

			// The task's change is refused: so is the message.
			if _, err := r.PostMessage(ctx, model.Message{ID: 3, TaskID: 99, ClientKey: "x"}, model.Task{ID: 99}, "Status"); !errors.Is(err, ErrNotFound) {
				t.Fatalf("a task that is gone: %v", err)
			}
			count(1)

			// The key is the task's; none is no key at all.
			for i, m := range []struct {
				task int64
				key  string
			}{{2, "k"}, {1, ""}, {1, ""}} {
				if err := post(int64(10+i), m.task, m.key, "ongoing"); err != nil {
					t.Fatalf("message %+v: %v", m, err)
				}
			}
			count(4)
			if has, _ := r.HasMessage(ctx, 1, ""); has {
				t.Fatal("no key counts as a key")
			}
		})
	}
}

// A browser that gets no answer sends again within milliseconds, while the
// first is still being written.
func TestPostMessage_AtOnce(t *testing.T) {
	ctx := context.Background()
	for name, r := range postMessageRepos(t) {
		t.Run(name, func(t *testing.T) {
			if err := r.conn(ctx).Create(&model.Task{ID: 1, Status: "ongoing"}).Error; err != nil {
				t.Fatal(err)
			}
			errs := make([]error, 8)
			var wg sync.WaitGroup
			for i := range errs {
				wg.Go(func() {
					_, errs[i] = r.PostMessage(ctx, model.Message{ID: int64(i + 1), TaskID: 1, ClientKey: "k"}, model.Task{ID: 1, UpdatedAt: time.Now()})
				})
			}
			wg.Wait()
			in := 0
			for _, err := range errs {
				if err == nil {
					in++
				} else if !errors.Is(err, gorm.ErrDuplicatedKey) {
					t.Errorf("refused with %v", err)
				}
			}
			if in != 1 {
				t.Errorf("%d went in, want 1", in)
			}
		})
	}
}
