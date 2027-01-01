// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"slices"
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
	StartedSince bool `gorm:"-"`
}

// tasksInHand is one statement, so that a task changing meanwhile is in it as
// it was before or after, never left out. A start by the workspace's agent that
// names nobody, as agentrq-ws's, may be this one's. A move puts a task's history
// down to the workspace it goes to, and a person's start to nobody: there the
// agent's own messages tell that it worked on it. The supervisor's in another
// workspace's task are the human's.
const tasksInHand = `SELECT t.id, t.workspace_id, t.agent_id, t.status, t.assignee, t.allow_all_commands, t.updated_at, t.given_back_at,
	EXISTS (SELECT 1 FROM task_state_transitions h WHERE h.task_id = t.id AND h.to_state = @ongoing AND (h.agent_id IN @agents OR h.agent_id = 0)
		AND (h.by_workspace_id = @workspace
			OR (t.workspace_id <> @workspace OR t.assignee <> 'human') AND EXISTS (SELECT 1 FROM messages m
				WHERE m.task_id = t.id AND m.sender = 'agent' AND m.by_workspace_id = @workspace AND (m.agent_id IN @agents OR m.agent_id = 0)))) AS taken_up
	FROM tasks t WHERE t.user_id = @user
		AND (t.updated_at >= @since OR t.workspace_id = @workspace AND t.status IN ('ongoing', 'blocked', 'notstarted'))`

// zoneSlack is more than any two zones are apart. SQLite compares times as text,
// zone and all, so its answer is that much too wide, and compared again here.
const zoneSlack = 27 * time.Hour

// ListTasksInHand lists the account's tasks changed since, in any workspace,
// and the open and not started ones of workspaceID, whose agent goes by
// agentIDs.
func (r *repository) ListTasksInHand(ctx context.Context, workspaceID, userID int64, agentIDs []int64, since, asked time.Time) ([]TaskInHand, error) {
	var tasks []TaskInHand
	if err := r.conn(ctx).Raw(tasksInHand, map[string]any{"workspace": workspaceID, "user": userID, "agents": agentIDs,
		"since": since.Add(-zoneSlack), "ongoing": model.TaskStateOngoing}).Scan(&tasks).Error; err != nil {
		return nil, err
	}
	var ongoing []int64
	tasks = slices.DeleteFunc(tasks, func(t TaskInHand) bool {
		if t.Status == "ongoing" {
			ongoing = append(ongoing, t.ID)
		}
		return t.UpdatedAt.Before(since) && (t.WorkspaceID != workspaceID || !slices.Contains([]string{"ongoing", "blocked", "notstarted"}, t.Status))
	})
	// Read after: one started in between is started since.
	var starts []model.TaskStateTransition
	if err := r.conn(ctx).Select("task_id", "created_at").Where("task_id IN ? AND to_state = ? AND created_at > ?", ongoing, model.TaskStateOngoing, asked.Add(-zoneSlack)).
		Find(&starts).Error; err != nil {
		return nil, err
	}
	for i := range tasks {
		tasks[i].StartedSince = slices.ContainsFunc(starts, func(h model.TaskStateTransition) bool {
			return h.TaskID == tasks[i].ID && h.CreatedAt.After(asked)
		})
	}
	return tasks, nil
}
