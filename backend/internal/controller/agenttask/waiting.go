// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agenttask

import (
	"context"

	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	modelMapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
)

// Waiting is the workspace's messages that wait for its agent.
type Waiting struct{ c Controller }

// Waiting is the workspace's messages that wait for its agent.
func (c Controller) Waiting() Waiting { return Waiting{c: c} }

// WaitedOn lists the tasks of every workspace with a message waiting, with
// only what says where they are.
func WaitedOn(repo base.Repository) func(context.Context) ([]entity.Task, error) {
	return func(ctx context.Context) ([]entity.Task, error) {
		rows, err := repo.ListTasksWaitedOn(ctx)
		return toEntities(rows, 0), err
	}
}

// toEntities is the rows of workspaceID, 0 for any.
func toEntities(rows []model.Task, workspaceID int64) []entity.Task {
	var tasks []entity.Task
	for _, m := range rows {
		if workspaceID == 0 || m.WorkspaceID == workspaceID {
			tasks = append(tasks, modelMapper.FromTaskModelToTaskEntity(m))
		}
	}
	return tasks
}

// Tasks lists the workspace's tasks with a message waiting.
func (w Waiting) Tasks(ctx context.Context) ([]entity.Task, error) {
	rows, err := w.c.Repo.ListTasksWaitedOn(ctx)
	return toEntities(rows, w.c.workspaceID), err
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

// Given has these messages wait no more, and tells the page.
func (w Waiting) Given(ctx context.Context, taskID int64, ids []int64) error {
	n, err := w.c.Repo.AgentHasMessages(ctx, taskID, ids)
	if n > 0 {
		w.publish(taskID, ids)
	}
	return err
}

// Drop has none of the task's messages wait any more, and tells the page.
func (w Waiting) Drop(ctx context.Context, taskID int64) error {
	n, err := w.c.Repo.DropWaitingMessages(ctx, taskID)
	if n > 0 {
		w.publish(taskID, nil)
	}
	return err
}

// publish names the messages that wait no more, none for all of the task's.
func (w Waiting) publish(taskID int64, ids []int64) {
	named := make([]string, len(ids))
	for i, id := range ids {
		named[i] = monoflake.ID(id).String()
	}
	w.c.Bus.Publish(w.c.workspaceID, w.c.owner, eventbus.Event{Type: "messages.given", Payload: map[string]any{
		"taskId": monoflake.ID(taskID).String(), "messageIds": named,
	}})
}
