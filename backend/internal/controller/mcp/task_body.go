// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"fmt"

	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

// UpdateTaskBodyFunc replaces a not started task's body.
type UpdateTaskBodyFunc func(ctx context.Context, taskID int64, body string) (entity.Task, error)

// UpdateTaskBodyParams is the payload of the task tool's
// updateBody action.
type UpdateTaskBodyParams struct {
	TaskID string `json:"taskId" jsonschema:"The ID of a not started task"`
	Body   string `json:"body" jsonschema:"The task's new body, its description, replacing the old one whole"`
}

// SetTaskBodies gives the server what changes a task's body.
// Called before the server is handed out, never after.
func (ps *WorkspaceServer) SetTaskBodies(fn UpdateTaskBodyFunc) {
	ps.updateBody = fn
}

func (ps *WorkspaceServer) handleUpdateTaskBody(ctx context.Context, req *mcp.CallToolRequest, params UpdateTaskBodyParams) (*mcp.CallToolResult, any, error) {
	ps.emitTelemetry(ctx, ActionMCPToolCall, "updateTaskBody", clientIdentityFromRequest(req))
	if err := ps.writable(ctx); err != nil {
		return toolError("%v", err), nil, nil
	}
	if params.TaskID == "" || params.Body == "" {
		return toolError("taskId and body are required"), nil, nil
	}
	id := monoflake.IDFromBase62(params.TaskID)
	if id == 0 {
		return toolError("invalid taskId format"), nil, nil
	}
	if ps.updateBody == nil {
		return toolError("this server cannot change a task's body"), nil, nil
	}
	updated, err := ps.updateBody(ctx, id.Int64(), params.Body)
	if err != nil {
		return toolError("failed to update task body: %v", err), nil, nil
	}
	ps.forgetHanded(id.Int64()) // the brief is another one now
	ps.bus.Publish(ps.workspaceID, ps.userID, eventbus.Event{
		Type:    "task.updated",
		Payload: mapper.FromEntityTaskToView(updated),
	})
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf("task %s body updated", params.TaskID)}},
	}, nil, nil
}
