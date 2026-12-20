// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agenttask

import (
	"context"
	"errors"
	"fmt"

	"github.com/agentrq/agentrq/backend/audit"
	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	modelMapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
)

// ToolCallUpdatedEvent carries one tool call that was made or answered.
const ToolCallUpdatedEvent = "toolCall.updated"

// RecordToolCall records a tool call on a task of this workspace, in one
// statement.
func (c Controller) RecordToolCall(ctx context.Context, tc entity.ToolCall) (entity.ToolCall, error) {
	tc.WorkspaceID = c.workspaceID
	created, err := c.Repo.CreateToolCall(ctx, modelMapper.FromToolCallEntityToToolCallModel(tc), c.uid())
	if errors.Is(err, base.ErrNotFound) {
		return entity.ToolCall{}, fmt.Errorf("task %s is not in this workspace", monoflake.ID(tc.TaskID).String())
	}
	if err != nil {
		return entity.ToolCall{}, err
	}
	c.audited(ctx, audit.ToolCallRecord, created.TaskID).Str("tool_call_id", monoflake.ID(created.ID).String()).Msg("tool call recorded")
	c.publishToolCall(created)
	return modelMapper.FromToolCallModelToToolCallEntity(created), nil
}

// AnswerToolCall records the permission decision on a tool call, or how it
// ended.
func (c Controller) AnswerToolCall(ctx context.Context, id int64, status, output string) error {
	updated, err := c.Repo.UpdateToolCallStatus(ctx, id, status, output)
	if err != nil {
		return err
	}
	c.audited(ctx, audit.ToolCallRecord, updated.TaskID).Str("tool_call_id", monoflake.ID(id).String()).Str("status", status).Msg("tool call answered")
	c.publishToolCall(updated)
	return nil
}

// publishToolCall puts one tool call on the stream, never its whole task: a
// long run makes thousands, and resending all of them on each one grew as N²
// (#921).
func (c Controller) publishToolCall(tc model.ToolCall) {
	c.Bus.Publish(c.workspaceID, c.owner, eventbus.Event{
		Type:    ToolCallUpdatedEvent,
		Payload: mapper.FromToolCallEntityToUpdatedView(c.workspaceID, modelMapper.FromToolCallModelToToolCallEntity(tc)),
	})
}
