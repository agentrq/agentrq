// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"fmt"
	"strings"

	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

// TaskBlockers is what a workspace's server reads and changes of the tasks
// others wait on.
type TaskBlockers interface {
	// IsHeld reports whether a task waits on another that is not completed.
	IsHeld(ctx context.Context, taskID int64) (bool, error)
	BlockedBy(ctx context.Context, taskID int64) ([]entity.TaskBlocker, error)
	UpdateBlockerTaskIDs(ctx context.Context, taskID int64, add, remove []int64) ([]entity.TaskBlocker, error)
}

// UpdateBlockerTaskIDsParams is the payload of the task tool's
// updateBlockerTaskIds action.
type UpdateBlockerTaskIDsParams struct {
	TaskID        string   `json:"taskId" jsonschema:"The ID of a not started task"`
	AddTaskIDs    []string `json:"addTaskIds,omitempty" jsonschema:"IDs of tasks of this workspace it must wait for, at most 20 in all"`
	RemoveTaskIDs []string `json:"removeTaskIds,omitempty" jsonschema:"IDs of tasks it no longer waits for"`
}

// SetTaskBlockers gives the server the links between tasks. Called before the
// server is handed out, never after.
func (ps *WorkspaceServer) SetTaskBlockers(b TaskBlockers) {
	ps.blockers = b
}

// waitsOnTask reports whether a not started task waits on another. One that
// cannot be read is held too: the poller asks again.
func (ps *WorkspaceServer) waitsOnTask(ctx context.Context, taskID int64) bool {
	if ps.blockers == nil {
		return false
	}
	waits, err := ps.blockers.IsHeld(ctx, taskID)
	if err != nil {
		zlog.Warn().Err(err).Int64("task_id", taskID).Msg("could not read whether a task waits on another")
	}
	return waits || err != nil
}

func (ps *WorkspaceServer) handleUpdateBlockerTaskIDs(ctx context.Context, req *mcp.CallToolRequest, params UpdateBlockerTaskIDsParams) (*mcp.CallToolResult, any, error) {
	ps.emitTelemetry(ctx, ActionMCPToolCall, "updateBlockerTaskIds", clientIdentityFromRequest(req))
	if err := ps.writable(ctx); err != nil {
		return toolError("%v", err), nil, nil
	}
	id := monoflake.IDFromBase62(params.TaskID)
	if id == 0 {
		return toolError("invalid taskId format"), nil, nil
	}
	add, addOK := toTaskIDs(params.AddTaskIDs)
	remove, removeOK := toTaskIDs(params.RemoveTaskIDs)
	if !addOK || !removeOK {
		return toolError("invalid id in addTaskIds or removeTaskIds"), nil, nil
	}
	if ps.blockers == nil {
		return toolError("this server cannot have a task wait on others"), nil, nil
	}
	blockedBy, err := ps.blockers.UpdateBlockerTaskIDs(ps.atWork(ctx, req), id.Int64(), add, remove)
	if err != nil {
		return toolError("failed to update blockerTaskIds: %v", err), nil, nil
	}
	text := fmt.Sprintf("task %s waits on no task", params.TaskID)
	if len(blockedBy) > 0 {
		text = fmt.Sprintf("task %s waits on: %s", params.TaskID, namedBlockers(blockedBy))
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil, nil
}

// waitingOnLine is the line of a task's details naming what it waits on, or
// "". Ids and statuses alone: a task of another workspace is not this agent's
// to read.
func (ps *WorkspaceServer) waitingOnLine(ctx context.Context, taskID int64) string {
	if ps.blockers == nil {
		return ""
	}
	blockedBy, err := ps.blockers.BlockedBy(ctx, taskID)
	if err != nil {
		zlog.Warn().Err(err).Int64("task_id", taskID).Msg("could not read what a task waits on")
	}
	if len(blockedBy) == 0 {
		return ""
	}
	return "\nWaiting on: " + namedBlockers(blockedBy)
}

func namedBlockers(blockedBy []entity.TaskBlocker) string {
	named := make([]string, len(blockedBy))
	for i, b := range blockedBy {
		named[i] = fmt.Sprintf("%s (%s)", monoflake.ID(b.TaskID), b.Status)
	}
	return strings.Join(named, ", ")
}

// toTaskIDs is the ids an agent sent as they are kept; false when one of them
// is none.
func toTaskIDs(sent []string) ([]int64, bool) {
	var ids []int64
	for _, s := range sent {
		id := monoflake.IDFromBase62(s).Int64()
		if id == 0 {
			return nil, false
		}
		ids = append(ids, id)
	}
	return ids, true
}
