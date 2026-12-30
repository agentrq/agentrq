// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// TaskInHand is what allow-all goes by of a task that a command of a
// workspace's agent may be for.
type TaskInHand struct {
	ID               int64
	WorkspaceID      int64
	AgentID          int64
	Status           string
	Assignee         string
	AllowAllCommands bool
	UpdatedAt        time.Time
	GivenBackAt      *time.Time
	// TakenUp says that the agent worked on it for that workspace.
	TakenUp bool
	// StartedSince says that it was set ongoing after the time asked about.
	StartedSince bool
}

// tasksInHand is one statement, so that a task changing meanwhile is in it as
// it was before or after, never left out. A move puts a task's history down to
// the workspace it goes to, and a person's start to nobody: there the agent's
// own messages tell that it worked on it. The supervisor's in another
// workspace's task are the human's.
const tasksInHand = `SELECT t.id, t.workspace_id, t.agent_id, t.status, t.assignee, t.allow_all_commands, t.updated_at, t.given_back_at,
	EXISTS (SELECT 1 FROM task_state_transitions h WHERE h.task_id = t.id AND h.to_state = @ongoing AND (h.agent_id IN @agents OR h.agent_id = 0)
		AND (h.by_workspace_id = @workspace AND (h.agent_id <> 0 OR t.agent_id = 0)
			OR (t.workspace_id <> @workspace OR t.assignee <> 'human') AND EXISTS (SELECT 1 FROM messages m
				WHERE m.task_id = t.id AND m.sender = 'agent' AND m.by_workspace_id = @workspace AND (m.agent_id IN @agents OR m.agent_id = 0)))) AS taken_up,
	EXISTS (SELECT 1 FROM task_state_transitions h WHERE h.task_id = t.id AND h.to_state = @ongoing AND h.created_at > @asked) AS started_since
	FROM tasks t WHERE t.user_id = @user
		AND (t.updated_at >= @since OR t.workspace_id = @workspace AND t.status IN ('ongoing', 'blocked', 'notstarted'))`

// ListTasksInHand lists the account's tasks changed since, in any workspace,
// and the open and not started ones of workspaceID, whose agent goes by
// agentIDs.
func (r *repository) ListTasksInHand(ctx context.Context, workspaceID, userID int64, agentIDs []int64, since, asked time.Time) ([]TaskInHand, error) {
	var tasks []TaskInHand
	// Local, as SQLite compares times as text.
	err := r.conn(ctx).Raw(tasksInHand, map[string]any{"workspace": workspaceID, "user": userID, "agents": agentIDs,
		"since": since.Local(), "asked": asked.Local(), "ongoing": model.TaskStateOngoing}).Scan(&tasks).Error
	return tasks, err
}
