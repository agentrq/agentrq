// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package livestream

import (
	"context"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
)

// recordingPublisher claims the events of one resource type and records the
// tasks it is told of.
type recordingPublisher struct {
	owns  entity.ResourceType
	seen  []entity.CRUDEvent
	tasks []int64
}

func (p *recordingPublisher) Publish(_ context.Context, ev entity.CRUDEvent) bool {
	p.seen = append(p.seen, ev)
	return ev.ResourceType == p.owns
}

func (p *recordingPublisher) TaskPublished(_ context.Context, t model.Task) {
	p.tasks = append(p.tasks, t.ID)
}

// A publisher sees every event first. One it claims core leaves alone, and
// every task core sends it is told of; one it does not, core sends as ever.
func TestForwardCRUDEvent_Publisher(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Workspace{}, &model.Task{}, &model.Message{}, &model.ToolCall{}, &model.TaskPlan{}, &model.TaskAgentSession{}); err != nil {
		t.Fatal(err)
	}
	const task = int64(101)
	for _, row := range []any{
		&model.Workspace{ID: memParent, UserID: memUser, Name: "parent"},
		&model.Task{ID: task, WorkspaceID: memParent, UserID: memUser, Title: "a task", Status: "ongoing"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	repo := base.New(sqliteConn{db: db})
	bus := eventbus.New()
	ch := bus.Subscribe(0, monoflake.ID(memUser).String())
	p := &recordingPublisher{owns: entity.ResourceWorkspace}

	ForwardCRUDEvent(context.Background(), repo, nil, bus,
		entity.CRUDEvent{WorkspaceID: memParent, UserID: memUser, ResourceType: entity.ResourceWorkspace, Action: entity.ActionWorkspaceCreate, ResourceID: memParent}, p)
	select {
	case line := <-ch:
		t.Fatalf("core sent a claimed event: %s", line)
	default:
	}

	ForwardCRUDEvent(context.Background(), repo, nil, bus,
		entity.CRUDEvent{WorkspaceID: memParent, UserID: memUser, ResourceType: entity.ResourceTask, Action: entity.ActionTaskUpdate, ResourceID: task}, p)
	select {
	case <-ch:
	default:
		t.Fatal("core sent no task event")
	}
	if len(p.seen) != 2 || len(p.tasks) != 1 || p.tasks[0] != task {
		t.Errorf("publisher saw %d events and tasks %v", len(p.seen), p.tasks)
	}
}
