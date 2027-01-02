// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/taskagent"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/kv"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/glebarez/sqlite"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"
)

// taskUpdates keeps the task updates published.
type taskUpdates struct {
	pubsub.Service
	events []entity.CRUDEvent
}

func (p *taskUpdates) Publish(_ context.Context, req pubsub.PublishRequest) (*pubsub.PublishResponse, error) {
	if e, ok := req.Event.(entity.CRUDEvent); ok && e.Action == entity.ActionTaskUpdate {
		p.events = append(p.events, e)
	}
	return &pubsub.PublishResponse{}, nil
}

// Every way a person changes a task publishes one update, which says the
// status changed only when it did: a status update is sent for no other.
func TestTaskUpdateSaysWhetherTheStatusChanged(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "t.db")), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Workspace{}, &model.MergedWorkspace{}, &model.Task{}, &model.TaskBlocker{}, &model.Message{}, &model.ToolCall{}, &model.TaskStateTransition{},
		&model.TaskLatency{}, &model.SlackTaskThread{}, &model.TaskAgentSession{}, &model.Agent{}, &model.AgentModel{},
		&model.AgentEffort{}, &model.AgentMode{}, &model.PanoDocTask{}); err != nil {
		t.Fatal(err)
	}
	repo := base.New(&realDB{db: db})
	published := &taskUpdates{}
	c := New(Params{IDGen: &seqIDGen{n: 1000}, Repository: repo, PubSub: published,
		TaskAgents: taskagent.New(taskagent.Params{Repository: repo, KV: kv.New(), Interval: time.Hour})})

	const taskID = 10
	user := monoflake.ID(7).String()
	for _, row := range []any{
		&model.Workspace{ID: 1, UserID: 7, Name: "one"},
		&model.Workspace{ID: 2, UserID: 7, Name: "two"},
		&model.Task{ID: taskID, WorkspaceID: 1, UserID: 7, Status: "notstarted", Assignee: "agent", CreatedAt: time.Now()},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	workspace := int64(1)

	status := func(to string) func() error {
		return func() error {
			_, err := c.UpdateTaskStatus(ctx, entity.UpdateTaskStatusRequest{WorkspaceID: workspace, TaskID: taskID, Status: to, UserID: user})
			return err
		}
	}
	reply := func() error {
		_, err := c.ReplyToTask(ctx, entity.ReplyToTaskRequest{WorkspaceID: workspace, TaskID: taskID, Text: "more", UserID: user})
		return err
	}
	respond := func() error {
		_, err := c.RespondToTask(ctx, entity.RespondToTaskRequest{WorkspaceID: workspace, TaskID: taskID, Action: "text", Text: "more", UserID: user})
		return err
	}
	assign := func(to string) func() error {
		return func() error {
			_, err := c.UpdateTaskAssignee(ctx, entity.UpdateTaskAssigneeRequest{WorkspaceID: workspace, TaskID: taskID, Assignee: to, UserID: user})
			return err
		}
	}
	schedule := func(cron string) func() error {
		return func() error {
			_, err := c.UpdateScheduledTask(ctx, entity.UpdateScheduledTaskRequest{WorkspaceID: workspace, TaskID: taskID, Title: "t", Body: "b", CronSchedule: cron, Assignee: "agent", UserID: user})
			return err
		}
	}
	followUp := func() error {
		_, err := c.FollowUpTask(ctx, entity.FollowUpTaskRequest{WorkspaceID: workspace, TaskID: taskID, Text: "again", UserID: user})
		return err
	}

	for _, step := range []struct {
		name    string
		do      func() error
		changed bool
	}{
		{"reorder", func() error {
			_, err := c.UpdateTaskOrder(ctx, entity.UpdateTaskOrderRequest{WorkspaceID: workspace, TaskID: taskID, SortOrder: 5, UserID: user})
			return err
		}, false},
		{"give to the human", assign("human"), false},
		{"give back", assign("agent"), false},
		{"edit", schedule(""), false},
		{"schedule it", schedule("0 9 * * *"), true},
		{"save the schedule again", schedule("0 9 * * *"), false},
		{"take the schedule off", schedule(""), true},
		{"a response that resumes nothing", respond, false},
		{"the same status", status("notstarted"), false},
		{"start", status("ongoing"), true},
		{"a reply while ongoing", reply, false},
		{"block", status("blocked"), true},
		{"a reply to a blocked task", reply, true},
		{"complete", status("completed"), true},
		{"a response reopens it", respond, true},
		{"complete again", status("completed"), true},
		{"a follow-up reopens it", followUp, true},
		{"a follow-up while waiting", followUp, false},
		{"start before the hand off", status("ongoing"), true},
		{"hand off", func() error {
			_, err := c.HandOffTask(ctx, entity.HandOffTaskRequest{WorkspaceID: workspace, TaskID: taskID, Agent: "codex-acp", UserID: user})
			return err
		}, true},
		{"move", func() error {
			_, err := c.MoveTask(ctx, entity.MoveTaskRequest{WorkspaceID: 1, TaskID: taskID, DestinationWorkspaceID: 2, UserID: user})
			workspace = 2
			return err
		}, false},
	} {
		published.events = nil
		if err := step.do(); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		if len(published.events) != 1 || published.events[0].StatusChanged != step.changed {
			t.Errorf("%s: published %+v, want one update with StatusChanged %v", step.name, published.events, step.changed)
		}
	}
}
