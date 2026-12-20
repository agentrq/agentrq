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

// Every write to a task or its messages is audited here, once it went
// through, whichever way it came: the REST API, CoreMCP and Slack share these
// methods, and the client their entry point put in ctx says which. Ids only,
// never a title, a body or a reply's text.

// auditTask starts the line of action on a task. A ctx with no client is the
// server's own work, which names the account itself.
func auditTask(ctx context.Context, a audit.Action, userID string, workspaceID, taskID int64) *zerolog.Event {
	e := audit.SuccessFromContext(ctx, a)
	if _, ok := audit.ClientFromContext(ctx); !ok && userID != "" {
		e = e.Str("user_id", userID)
	}
	return e.Str("workspace_id", monoflake.ID(workspaceID).String()).Str("task_id", monoflake.ID(taskID).String())
}

func (c *controller) CreateTask(ctx context.Context, req entity.CreateTaskRequest) (*entity.CreateTaskResponse, error) {
	rs, err := c.createTask(ctx, req)
	if err == nil {
		auditTask(ctx, audit.TaskCreate, req.UserID, rs.Task.WorkspaceID, rs.Task.ID).Msg("task created")
	}
	return rs, err
}

func (c *controller) RespondToTask(ctx context.Context, req entity.RespondToTaskRequest) (*entity.RespondToTaskResponse, error) {
	rs, err := c.respondToTask(ctx, req)
	if err == nil {
		auditTask(ctx, audit.TaskRespond, req.UserID, req.WorkspaceID, req.TaskID).Str("response", req.Action).Msg("task answered")
	}
	return rs, err
}

func (c *controller) UpdateTaskStatus(ctx context.Context, req entity.UpdateTaskStatusRequest) (*entity.UpdateTaskStatusResponse, error) {
	rs, err := c.updateTaskStatus(ctx, req)
	if err == nil {
		auditTask(ctx, audit.TaskStatusUpdate, req.UserID, req.WorkspaceID, req.TaskID).Str("status", req.Status).Msg("task status changed")
	}
	return rs, err
}

func (c *controller) UpdateTaskOrder(ctx context.Context, req entity.UpdateTaskOrderRequest) (*entity.UpdateTaskOrderResponse, error) {
	rs, err := c.updateTaskOrder(ctx, req)
	if err == nil {
		auditTask(ctx, audit.TaskOrderUpdate, req.UserID, req.WorkspaceID, req.TaskID).Msg("task moved in its list")
	}
	return rs, err
}

func (c *controller) UpdateTaskAssignee(ctx context.Context, req entity.UpdateTaskAssigneeRequest) (*entity.UpdateTaskAssigneeResponse, error) {
	rs, err := c.updateTaskAssignee(ctx, req)
	if err == nil {
		auditTask(ctx, audit.TaskAssigneeUpdate, req.UserID, req.WorkspaceID, req.TaskID).Str("assignee", req.Assignee).Msg("task assignee changed")
	}
	return rs, err
}

func (c *controller) UpdateTaskTitle(ctx context.Context, req entity.UpdateTaskTitleRequest) (*entity.UpdateTaskTitleResponse, error) {
	rs, err := c.updateTaskTitle(ctx, req)
	if err == nil {
		auditTask(ctx, audit.TaskTitleUpdate, req.UserID, req.WorkspaceID, req.TaskID).Msg("task title changed")
	}
	return rs, err
}

func (c *controller) MoveTask(ctx context.Context, req entity.MoveTaskRequest) (*entity.MoveTaskResponse, error) {
	rs, err := c.moveTask(ctx, req)
	if err == nil {
		auditTask(ctx, audit.TaskMove, req.UserID, req.WorkspaceID, req.TaskID).
			Str("destination_workspace_id", monoflake.ID(req.DestinationWorkspaceID).String()).Msg("task moved to another workspace")
	}
	return rs, err
}

func (c *controller) UpdateTaskAllowAllCommands(ctx context.Context, req entity.UpdateTaskAllowAllCommandsRequest) (*entity.UpdateTaskAllowAllCommandsResponse, error) {
	rs, err := c.updateTaskAllowAllCommands(ctx, req)
	if err == nil {
		auditTask(ctx, audit.TaskAllowAllUpdate, req.UserID, req.WorkspaceID, req.TaskID).Bool("allow_all", req.AllowAllCommands).Msg("task allow-all changed")
	}
	return rs, err
}

func (c *controller) UpdateTaskBody(ctx context.Context, req entity.UpdateTaskBodyRequest) (*entity.UpdateTaskBodyResponse, error) {
	rs, err := c.updateTaskBody(ctx, req)
	if err == nil {
		auditTask(ctx, audit.TaskBodyUpdate, req.UserID, req.WorkspaceID, req.TaskID).Msg("task body changed")
	}
	return rs, err
}

func (c *controller) ReplyToTask(ctx context.Context, req entity.ReplyToTaskRequest) (*entity.ReplyToTaskResponse, error) {
	rs, err := c.replyToTask(ctx, req)
	if err == nil {
		auditTask(ctx, audit.MessageCreate, req.UserID, req.WorkspaceID, req.TaskID).Str("message_id", monoflake.ID(rs.MessageID).String()).Msg("reply posted")
	}
	return rs, err
}

func (c *controller) DeleteTask(ctx context.Context, req entity.DeleteTaskRequest) (*entity.DeleteTaskResponse, error) {
	rs, err := c.deleteTask(ctx, req)
	if err == nil {
		auditTask(ctx, audit.TaskDelete, req.UserID, req.WorkspaceID, req.TaskID).Msg("task deleted")
	}
	return rs, err
}

func (c *controller) UpdateScheduledTask(ctx context.Context, req entity.UpdateScheduledTaskRequest) (*entity.UpdateScheduledTaskResponse, error) {
	rs, err := c.updateScheduledTask(ctx, req)
	if err == nil {
		auditTask(ctx, audit.TaskScheduleUpdate, req.UserID, req.WorkspaceID, req.TaskID).Msg("scheduled task changed")
	}
	return rs, err
}

func (c *controller) FollowUpTask(ctx context.Context, req entity.FollowUpTaskRequest) (*entity.FollowUpTaskResponse, error) {
	rs, err := c.followUpTask(ctx, req)
	if err == nil {
		auditTask(ctx, audit.TaskFollowUp, req.UserID, req.WorkspaceID, req.TaskID).
			Str("follow_up_task_id", monoflake.ID(rs.Task.ID).String()).Str("message_id", monoflake.ID(rs.MessageID).String()).Msg("task followed up")
	}
	return rs, err
}

func (c *controller) ForkTask(ctx context.Context, req entity.ForkTaskRequest) (*entity.ForkTaskResponse, error) {
	rs, err := c.forkTask(ctx, req)
	if err == nil {
		auditTask(ctx, audit.TaskFork, req.UserID, req.WorkspaceID, req.TaskID).Str("fork_task_id", monoflake.ID(rs.Task.ID).String()).Msg("task forked")
	}
	return rs, err
}

func (c *controller) HandOffTask(ctx context.Context, req entity.HandOffTaskRequest) (*entity.HandOffTaskResponse, error) {
	rs, err := c.handOffTask(ctx, req)
	if err == nil {
		auditTask(ctx, audit.TaskHandoff, req.UserID, req.WorkspaceID, req.TaskID).Str("agent", req.Agent).Msg("task handed off")
	}
	return rs, err
}

func (c *controller) SendA2uiAction(ctx context.Context, req entity.SendA2uiActionRequest) (*entity.SendA2uiActionResponse, error) {
	rs, err := c.sendA2uiAction(ctx, req)
	if err == nil {
		auditTask(ctx, audit.A2UIAction, req.UserID, req.WorkspaceID, req.TaskID).
			Str("card_message_id", monoflake.ID(req.MessageID).String()).Str("message_id", monoflake.ID(rs.MessageID).String()).Msg("card answered")
	}
	return rs, err
}

func (c *controller) CloseExpiredElicitation(ctx context.Context, req entity.CloseExpiredElicitationRequest) (*entity.CloseExpiredElicitationResponse, error) {
	rs, err := c.closeExpiredElicitation(ctx, req)
	if err == nil {
		auditTask(ctx, audit.ElicitationExpireClose, req.UserID, req.WorkspaceID, req.TaskID).Msg("expired question closed")
	}
	return rs, err
}

func (c *controller) UpdateMessageMetadata(ctx context.Context, req entity.UpdateMessageMetadataRequest) error {
	err := c.updateMessageMetadata(ctx, req)
	if err == nil {
		auditTask(ctx, audit.MessageMetadataUpdate, req.UserID, req.WorkspaceID, req.TaskID).Str("message_id", monoflake.ID(req.MessageID).String()).Msg("message metadata changed")
	}
	return err
}
