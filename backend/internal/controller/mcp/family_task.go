// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"fmt"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// GetFamilyTaskFunc reads a task of any workspace in the fork family, and
// that workspace's name.
type GetFamilyTaskFunc func(ctx context.Context, taskID int64) (entity.Task, string, error)

// SetFamilyTask lets get and getAttachment read the tasks of the workspace's
// parent and of the parent's forks; unset, they read only its own.
func (ps *WorkspaceServer) SetFamilyTask(read GetFamilyTaskFunc) { ps.getFamilyTask = read }

// readableTask is a task for an agent to look at: the workspace's own, or one
// of its fork family's, which is not own and comes with its workspace's name.
func (ps *WorkspaceServer) readableTask(ctx context.Context, taskID int64) (t entity.Task, workspace string, own bool, err error) {
	t, err = ps.getTask(ctx, taskID)
	if !errors.Is(err, entity.ErrNotFound) || ps.getFamilyTask == nil {
		return t, "", true, err
	}
	t, workspace, err = ps.getFamilyTask(ctx, taskID)
	return t, workspace, t.WorkspaceID == ps.workspaceID, err // moved in meanwhile
}

// familyTaskText is another workspace's task as get answers it. Nothing is
// noted as read or given: that is for the agent whose task it is, which would
// otherwise never be sent its waiting messages.
func (ps *WorkspaceServer) familyTaskText(ctx context.Context, t entity.Task, workspace string, params GetTaskParams) string {
	text := fmt.Sprintf("Task details (read only: it is a task of workspace %q, not yours to work on, change or reply to):\n", workspace) +
		taskIDLine(t) + ps.taskText(ctx, t, followUpText(followUpsIn(t.Messages)), t.Body)
	if params.IncludeConversation {
		text += "\n\nConversation:\n" + buildConversationJSON(t, params.Cursor, params.Limit)
	}
	return text
}
