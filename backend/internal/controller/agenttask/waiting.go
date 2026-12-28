// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agenttask

import (
	"context"

	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	modelMapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
)

// Waiting is the workspace's messages that wait for its agent.
type Waiting struct{ c Controller }

// Waiting is the workspace's messages that wait for its agent.
func (c Controller) Waiting() Waiting { return Waiting{c: c} }

// WaitedOn lists the tasks of these workspaces with a message waiting, with
// only what says where they are.
func WaitedOn(repo base.Repository) func(context.Context, []int64) ([]entity.Task, error) {
	return func(ctx context.Context, workspaceIDs []int64) ([]entity.Task, error) {
		rows, err := repo.ListTasksWaitedOn(ctx, workspaceIDs)
		return modelMapper.FromTaskModelsToTaskEntities(rows), err
	}
}

// Tasks lists the workspace's tasks with a message waiting.
func (w Waiting) Tasks(ctx context.Context) ([]entity.Task, error) {
	return WaitedOn(w.c.Repo)(ctx, []int64{w.c.workspaceID})
}

// Messages lists a task's waiting messages, oldest first.
func (w Waiting) Messages(ctx context.Context, taskID int64) ([]entity.Message, error) {
	rows, err := w.c.Repo.ListWaitingMessages(ctx, taskID)
	var messages []entity.Message
	for _, m := range rows {
		messages = append(messages, modelMapper.FromMessageModelToMessageEntity(m))
	}
	return messages, err
}

// Read tells the page that the agent has these messages, which wait on.
func (w Waiting) Read(taskID int64, ids []int64) { w.publish(taskID, ids) }

// Given has these messages wait no more, and tells the page.
func (w Waiting) Given(ctx context.Context, taskID int64, ids []int64) error {
	n, err := w.c.Repo.AgentHasMessages(ctx, taskID, ids)
	if n > 0 {
		w.publish(taskID, ids)
	}
	return err
}

// Hold has none of the task's messages wait any more, marks each as not
// delivered, and sends the page the task.
func (w Waiting) Hold(ctx context.Context, taskID int64) error {
	n, err := w.c.Repo.HoldWaitingMessages(ctx, taskID)
	if err != nil || n == 0 {
		return err
	}
	t, err := w.c.Repo.GetTask(ctx, w.c.workspaceID, taskID, w.c.uid())
	if err != nil {
		return err
	}
	w.c.publishTask(w.c.taskView(ctx, t))
	return nil
}

// publish names the messages that wait no more.
func (w Waiting) publish(taskID int64, ids []int64) {
	named := make([]string, len(ids))
	for i, id := range ids {
		named[i] = monoflake.ID(id).String()
	}
	w.c.Bus.Publish(w.c.workspaceID, w.c.owner, eventbus.Event{Type: "messages.given", Payload: map[string]any{
		"taskId": monoflake.ID(taskID).String(), "messageIds": named,
	}})
}
