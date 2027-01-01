// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

// A task's messages come in the order they were made, the id deciding between
// two of the same time. A database asked for no order answers rows as it
// finds them, and Postgres moves a row that is updated. SQLite keeps a time as
// text with its zone, which sorts wrongly across a change of the server's
// clock.
func TestATasksMessagesComeInTheOrderTheyWereMade(t *testing.T) {
	ctx := context.Background()
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		if err := db.AutoMigrate(&model.Task{}, &model.Message{}, &model.ToolCall{}); err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&model.Task{ID: 10, WorkspaceID: 1, UserID: 2}).Error; err != nil {
			t.Fatal(err)
		}
		at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
		// Each a card that waits, so that a list of tasks carries all of them.
		card := datatypes.JSON(`{"type":"permission_request","requestId":"r","status":"pending"}`)
		// Stored in neither order: the latest first, and 4, made before all,
		// last of the ids.
		zone := func(t time.Time, hours int) time.Time { return t.In(time.FixedZone("", hours*60*60)) }
		for _, m := range []model.Message{
			{ID: 3, CreatedAt: zone(at.Add(2*time.Second), -1)},
			{ID: 2, CreatedAt: zone(at, 1)},
			{ID: 1, CreatedAt: at},
			{ID: 4, CreatedAt: zone(at.Add(-time.Second), 5)},
		} {
			m.TaskID, m.UserID, m.Metadata = 10, 2, card
			if err := db.Create(&m).Error; err != nil {
				t.Fatal(err)
			}
		}
		if err := db.Model(&model.Message{}).Where("id = ?", 1).UpdateColumn("text", "changed").Error; err != nil {
			t.Fatal(err)
		}

		want := []int64{4, 1, 2, 3}
		check := func(name string, msgs []model.Message, err error) {
			t.Helper()
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			var got []int64
			for _, m := range msgs {
				got = append(got, m.ID)
			}
			if !slices.Equal(got, want) {
				t.Errorf("%s gave messages %v, want %v", name, got, want)
			}
		}

		task, err := r.GetTask(ctx, 1, 10, 2)
		check("GetTask", task.Messages, err)

		listed, err := r.ListTasks(ctx, TaskFilter{WorkspaceID: 1, PreloadMessages: true, AsOf: at}, 2)
		if err != nil || len(listed) != 1 {
			t.Fatalf("ListTasks: %d tasks, %v", len(listed), err)
		}
		check("ListTasks", listed[0].Messages, nil)

		msgs, err := r.ListMessages(ctx, 10)
		check("ListMessages", msgs, err)

		msgs, err = r.ExportMessages(ctx, []int64{10})
		check("ExportMessages", msgs, err)

		if err := db.Model(&model.Message{}).Where("task_id = ?", 10).UpdateColumn("waits_for_agent", true).Error; err != nil {
			t.Fatal(err)
		}
		msgs, err = r.ListWaitingMessages(ctx, 10)
		check("ListWaitingMessages", msgs, err)
	})
}
