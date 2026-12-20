// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"

	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// A task's work is not audited: its messages, status, title, body, schedule
// and moves are the person's or the agent's own, and change nothing about how
// the system behaves. Audited here, whichever way it came (the REST API,
// CoreMCP and Slack share these methods, and the client their entry point put
// in ctx says which): whether its agent may run commands without asking, and
// its deletion, which destroys its conversation.

// auditTask starts the line of action on a task. A ctx with no client is the
// server's own work, which names the account itself.
func auditTask(ctx context.Context, a audit.Action, userID string, workspaceID, taskID int64) *zerolog.Event {
	e := audit.SuccessFromContext(ctx, a)
	if _, ok := audit.ClientFromContext(ctx); !ok && userID != "" {
		e = e.Str("user_id", userID)
	}
	return e.Str("workspace_id", monoflake.ID(workspaceID).String()).Str("task_id", monoflake.ID(taskID).String())
}

// CreateTask is CreateTaskStoring's, where add-ons create theirs too.
func (c *controller) CreateTask(ctx context.Context, req entity.CreateTaskRequest) (*entity.CreateTaskResponse, error) {
	return c.CreateTaskStoring(ctx, req, nil)
}

func (c *controller) UpdateTaskAllowAllCommands(ctx context.Context, req entity.UpdateTaskAllowAllCommandsRequest) (*entity.UpdateTaskAllowAllCommandsResponse, error) {
	rs, err := c.updateTaskAllowAllCommands(ctx, req)
	if err == nil {
		auditTask(ctx, audit.WorkspaceTaskAllowAllUpdate, req.UserID, req.WorkspaceID, req.TaskID).Bool("allow_all", req.AllowAllCommands).Msg("task allow-all changed")
	}
	return rs, err
}

func (c *controller) DeleteTask(ctx context.Context, req entity.DeleteTaskRequest) (*entity.DeleteTaskResponse, error) {
	rs, err := c.deleteTask(ctx, req)
	if err == nil {
		auditTask(ctx, audit.WorkspaceTaskDelete, req.UserID, req.WorkspaceID, req.TaskID).Msg("task deleted")
	}
	return rs, err
}
