// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/agenttask"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	modelMapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
)

// UpdateBlockerTaskIDs adds and removes what a task waits on, until it starts.
func (c *controller) UpdateBlockerTaskIDs(ctx context.Context, req entity.UpdateBlockerTaskIDsRequest) (*entity.UpdateBlockerTaskIDsResponse, error) {
	if _, err := c.ensureActiveWorkspace(ctx, req.WorkspaceID, req.UserID); err != nil {
		return nil, err
	}
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	m, err := c.repository.GetTaskRow(ctx, req.WorkspaceID, req.TaskID, uid)
	if err != nil {
		return nil, err
	}
	t := modelMapper.FromTaskModelToTaskEntity(m)
	if err := agenttask.ChangeBlockers(ctx, c.repository, t, 0, req.AddTaskIDs, req.RemoveTaskIDs); err != nil {
		return nil, err
	}
	c.emitEvent(ctx, entity.CRUDEvent{
		Action:       entity.ActionTaskBlockersUpdate,
		WorkspaceID:  t.WorkspaceID,
		UserID:       t.UserID,
		ResourceType: entity.ResourceTask,
		ResourceID:   t.ID,
		Actor:        actorOf(ctx),
	})
	rs := &entity.UpdateBlockerTaskIDsResponse{Task: t}
	rs.BlockedBy, rs.Blocks, err = c.taskBlockers(ctx, uid, t.ID)
	if err != nil {
		return nil, err
	}
	rs.Task.WaitingOn = openBlockers(rs.BlockedBy)
	return rs, nil
}

// taskBlockers is the tasks a task waits on, and those waiting on it.
func (c *controller) taskBlockers(ctx context.Context, userID, taskID int64) (blockedBy, blocks []entity.TaskBlocker, err error) {
	by, of, err := c.repository.ListTaskBlockers(ctx, userID, taskID)
	return modelMapper.FromTaskModelsToTaskBlockerEntities(by), modelMapper.FromTaskModelsToTaskBlockerEntities(of), err
}

// openBlockers counts those not completed.
func openBlockers(blockedBy []entity.TaskBlocker) *int {
	n := 0
	for _, b := range blockedBy {
		if b.Status != "completed" {
			n++
		}
	}
	return &n
}

// countWaitingOn fills WaitingOn of the tasks that have not started, the only
// ones a blocker holds.
func (c *controller) countWaitingOn(ctx context.Context, tasks []entity.Task) error {
	var ids []int64
	for _, t := range tasks {
		if entity.MayWait(t.Status) {
			ids = append(ids, t.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	open, err := c.repository.CountOpenBlockers(ctx, ids)
	if err != nil {
		return err
	}
	for i, t := range tasks {
		if entity.MayWait(t.Status) {
			n := open[t.ID]
			tasks[i].WaitingOn = &n
		}
	}
	return nil
}
