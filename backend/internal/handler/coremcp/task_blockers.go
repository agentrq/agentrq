// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"context"

	mcpevent "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	apiMapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

type UpdateBlockerTaskIDsParams struct {
	WorkspaceID   string   `json:"workspaceId" jsonschema:"The workspace's ID (base62)."`
	TaskID        string   `json:"taskId" jsonschema:"The ID (base62) of a not started task."`
	AddTaskIDs    []string `json:"addTaskIds,omitempty" jsonschema:"Tasks of any workspace (base62) it must wait for, at most 20 in all."`
	RemoveTaskIDs []string `json:"removeTaskIds,omitempty" jsonschema:"Tasks (base62) it no longer waits for."`
	Verbose       bool     `json:"verbose,omitempty" jsonschema:"true answers with the whole task, and the tasks it waits for as blockedBy; by default only its id, workspaceId, title, status, assignee and updatedAt."`
}

func (s *WorkspaceServer) handleUpdateBlockerTaskIDs(ctx context.Context, req *mcp.CallToolRequest, args UpdateBlockerTaskIDsParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "updateBlockerTaskIds", parseID(args.WorkspaceID))
	add, addOK := apiMapper.FromTaskIDViewsToTaskIDs(args.AddTaskIDs)
	remove, removeOK := apiMapper.FromTaskIDViewsToTaskIDs(args.RemoveTaskIDs)
	if !addOK || !removeOK {
		return errorResponse(errInvalidBlockerID), nil, nil
	}
	res, err := s.crud.UpdateBlockerTaskIDs(ctx, entity.UpdateBlockerTaskIDsRequest{
		UserID:        getUserID(ctx),
		WorkspaceID:   parseID(args.WorkspaceID),
		TaskID:        parseID(args.TaskID),
		AddTaskIDs:    add,
		RemoveTaskIDs: remove,
	})
	if err != nil {
		return errorResponse(err), nil, nil
	}
	return taskChanged(args.Verbose, res.Task, 0, func() []byte { return apiMapper.FromUpdateBlockerTaskIDsResponseEntityToHTTPResponse(res) }), nil, nil
}
