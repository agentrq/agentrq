// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"fmt"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	modelMapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/mustafaturan/monoflake"
)

// toolCallUpdatedEvent carries one tool call that was made or answered.
const toolCallUpdatedEvent = "toolCall.updated"

// toolCallRecorder stores the tool calls a workspace's agent makes.
type toolCallRecorder struct {
	repo        base.Repository
	bus         *eventbus.Bus
	workspaceID int64
	owner       string
}

// create records a tool call on a task of this workspace, in one statement.
func (r toolCallRecorder) create(ctx context.Context, tc entity.ToolCall) (entity.ToolCall, error) {
	tc.WorkspaceID = r.workspaceID
	created, err := r.repo.CreateToolCall(ctx, modelMapper.FromToolCallEntityToToolCallModel(tc), monoflake.IDFromBase62(r.owner).Int64())
	if errors.Is(err, base.ErrNotFound) {
		return entity.ToolCall{}, fmt.Errorf("task %s is not in this workspace", monoflake.ID(tc.TaskID).String())
	}
	if err != nil {
		return entity.ToolCall{}, err
	}
	r.publish(created)
	return modelMapper.FromToolCallModelToToolCallEntity(created), nil
}

// answer records the permission decision on a tool call, or how it ended.
func (r toolCallRecorder) answer(ctx context.Context, id int64, status, output string) error {
	updated, err := r.repo.UpdateToolCallStatus(ctx, id, status, output)
	if err != nil {
		return err
	}
	r.publish(updated)
	return nil
}

// publish puts one tool call on the stream, never its whole task: a long run
// makes thousands, and resending all of them on each one grew as N² (#921).
func (r toolCallRecorder) publish(tc model.ToolCall) {
	r.bus.Publish(r.workspaceID, r.owner, eventbus.Event{
		Type:    toolCallUpdatedEvent,
		Payload: mapper.FromModelToolCallToUpdatedView(r.workspaceID, tc),
	})
}
