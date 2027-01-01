// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
)

// The whole path, as main wires it: when a task is completed, the topic the
// add-ons read tells of the one that waits on it, once.
func TestTheAppTellsTheTopicOfAWaitingTask(t *testing.T) {
	a := newTestApp(t)
	const owner, workspace, blocker, held = int64(31), int64(41), int64(51), int64(52)
	db, err := gorm.Open(sqlite.Open(os.Getenv("AGENTRQ_SQLITE_DSN")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []any{
		&model.Workspace{ID: workspace, UserID: owner, Name: "worker"},
		&model.Task{ID: blocker, WorkspaceID: workspace, UserID: owner, Status: "completed"},
		&model.Task{ID: held, WorkspaceID: workspace, UserID: owner, Status: "notstarted"},
		&model.TaskBlocker{TaskID: held, BlockerID: blocker, UserID: owner},
	} {
		err = errors.Join(err, db.Create(row).Error)
	}
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	sub, err := a.pubsub.Subscribe(ctx, pubsub.SubscribeRequest{PubSubID: entity.PubSubTopicCRUD, Buffer: 16})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sub.Done)
	completed := entity.CRUDEvent{Action: entity.ActionTaskUpdate, WorkspaceID: workspace, UserID: owner, ResourceType: entity.ResourceTask, ResourceID: blocker, StatusChanged: true}
	if _, err := a.pubsub.Publish(ctx, pubsub.PublishRequest{PubSubID: entity.PubSubTopicCRUD, Event: completed}); err != nil {
		t.Fatal(err)
	}
	heard := 0
	for wait := 10 * time.Second; ; {
		select {
		case msg := <-sub.Events:
			if ev, ok := msg.(entity.CRUDEvent); ok && ev.ResourceID == held && ev.Action == entity.ActionTaskUpdate {
				heard++
				// Any more would come at once.
				wait = 300 * time.Millisecond
			}
		case <-time.After(wait):
			if heard != 1 {
				t.Errorf("the topic told of the waiting task %d times, want once", heard)
			}
			return
		}
	}
}
